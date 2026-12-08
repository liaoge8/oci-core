package ociclient

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"

	"ocicore/internal/i18n"
)

// 容量报告里的可用状态。
const (
	// CapacityAvailable 表示当前有容量。
	//
	// 注意这只是"值得一试"，不是"一定能开"：报告反映的是宿主机池的整体状态，
	// 真正的分配还要看那一瞬间的争抢。社区里有明确记录报告说 AVAILABLE 而
	// LaunchInstance 仍然失败的情况（oracle/oci-cli#748）。
	// 所以它只能当过滤器，不能当判据。
	CapacityAvailable = "AVAILABLE"
	// CapacityOutOfHost 表示该可用域此刻没有这种规格的宿主机容量。
	CapacityOutOfHost = "OUT_OF_HOST_CAPACITY"
	// CapacityHardwareNotSupported 表示这个区域压根没部署这种硬件。
	//
	// 和"暂时没货"是两回事：这个状态不会因为等待而改变，
	// 对它做轮询监控是纯粹的浪费，UI 上必须和 OUT_OF_HOST_CAPACITY 区分开。
	CapacityHardwareNotSupported = "HARDWARE_NOT_SUPPORTED"
)

// 故障域的规范名：一个可用域里固定三个，OCI 只认这三个。
const (
	// FaultDomain1 是 FAULT-DOMAIN-1。
	FaultDomain1 = "FAULT-DOMAIN-1"
	// FaultDomain2 是 FAULT-DOMAIN-2。
	FaultDomain2 = "FAULT-DOMAIN-2"
	// FaultDomain3 是 FAULT-DOMAIN-3。
	FaultDomain3 = "FAULT-DOMAIN-3"
)

// NormalizeFaultDomain 把输入规整成规范的故障域名。
//
// 空串表示"不指定"（创建时自动选择，监控时看整个可用域），返回 "" 与 true。
// 大小写不敏感，前后空白忽略；规范名之外的任何值都返回 false，
// 调用方据此报 400，而不是静默把它当成自动——静默降级会让用户以为
// 自己盯住了 FD-3，实际却在看整个 AD。
func NormalizeFaultDomain(s string) (string, bool) {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "":
		return "", true
	case FaultDomain1:
		return FaultDomain1, true
	case FaultDomain2:
		return FaultDomain2, true
	case FaultDomain3:
		return FaultDomain3, true
	default:
		return "", false
	}
}

// CapacityShapeRequest 是要查询的一个规格。
type CapacityShapeRequest struct {
	InstanceShape string `json:"instanceShape"`
	// InstanceShapeConfig 只有弹性规格需要。固定规格（如 E2.1.Micro）带上会被拒。
	InstanceShapeConfig *ShapeConfig `json:"instanceShapeConfig,omitempty"`
	FaultDomain         string       `json:"faultDomain,omitempty"`
}

// CapacityShapeAvailability 是报告里一个规格的结果。
type CapacityShapeAvailability struct {
	InstanceShape       string       `json:"instanceShape"`
	InstanceShapeConfig *ShapeConfig `json:"instanceShapeConfig,omitempty"`
	FaultDomain         string       `json:"faultDomain,omitempty"`
	AvailabilityStatus  string       `json:"availabilityStatus"`
	// AvailableCount 不是所有规格都返回，缺省为 0。0 不代表"没有"，
	// 判断有没有容量一律看 AvailabilityStatus。
	AvailableCount int64 `json:"availableCount,omitempty"`
}

// CapacityReport 是一次容量查询的结果。
type CapacityReport struct {
	CompartmentID       string                      `json:"compartmentId"`
	AvailabilityDomain  string                      `json:"availabilityDomain"`
	ShapeAvailabilities []CapacityShapeAvailability `json:"shapeAvailabilities"`
	TimeCreated         time.Time                   `json:"timeCreated"`
}

// CapacityPermissionHint 是容量报告被拒时给用户的处理建议。
//
// 这项权限不含在 instance-family 里，只授了计算/网络/存储三项的 IAM 用户
// 一定会撞上。Oracle 返回的是笼统的 NotAuthorizedOrNotFound，不点明缺什么。
var CapacityPermissionHint = i18n.M("oci.capacity_perm_hint")

// CapacityErrorText 把容量报告的错误压成一行；无权限时附上需要补的策略。
func CapacityErrorText(err error) string {
	apiErr, ok := AsAPIError(err)
	if !ok {
		return err.Error()
	}
	if apiErr.Class == ClassNotAuthorized {
		return apiErr.Message + " (" + CapacityPermissionHint + ")"
	}
	if advice := apiErr.Advice(); advice != "" {
		return apiErr.Message + "（" + advice + "）"
	}
	return apiErr.Message
}

// CreateCapacityReport 查询某个可用域里指定规格的容量。
//
// 这是个**只读**操作：不创建任何资源、不消耗配额、不占用额度，
// 和反复调 LaunchInstance 完全不是一个风险量级。用它先过滤一遍，
// 能把真正的创建请求量砍掉一个数量级——而风控盯的正是创建请求。
//
// 两个容易踩的点：
//   - compartmentId 必须是**租户根分区**（tenancy OCID），子分区会被拒。
//     所以这里不收分区参数，固定用租户 OCID——别让调用方传账号配置的分区。
//   - 一次只能查一个可用域。要覆盖一个区域的三个 AD 就是三次调用。
//
// 只能查已订阅的区域：请求签名后发往 iaas.{region}.oraclecloud.com，
// 未订阅的区域租户在那儿没有存在，会被直接拒掉。永久免费账号更严格，
// 实例只能开在 home region，通常也订阅不了第二个区域。
func (c *Client) CreateCapacityReport(ctx context.Context, region,
	availabilityDomain string, shapes []CapacityShapeRequest) (*CapacityReport, error) {

	body := map[string]any{
		"compartmentId":       c.creds.TenancyOCID,
		"availabilityDomain":  availabilityDomain,
		"shapeAvailabilities": shapes,
	}

	var out CapacityReport
	_, err := c.Do(ctx, Request{
		Method:  http.MethodPost,
		Service: ServiceCore,
		Path:    "/computeCapacityReports",
		Region:  region,
		Body:    body,
	}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// HasCapacity 在报告里查某个规格是否有容量。
//
// 找不到该规格时返回 false —— 报告没提到就当没有，宁可少试一次，
// 也不要因为解析不到而退回"直接开干"。
func (r *CapacityReport) HasCapacity(shape string) bool {
	if r == nil {
		return false
	}
	for _, a := range r.ShapeAvailabilities {
		if a.InstanceShape == shape {
			return a.AvailabilityStatus == CapacityAvailable
		}
	}
	return false
}

// StatusOf 返回某个规格的可用状态，找不到时返回空串。
func (r *CapacityReport) StatusOf(shape string) string {
	if r == nil {
		return ""
	}
	for _, a := range r.ShapeAvailabilities {
		if a.InstanceShape == shape {
			return a.AvailabilityStatus
		}
	}
	return ""
}

// StatusOfFD 返回某个规格在指定故障域的可用状态，找不到时返回空串。
func (r *CapacityReport) StatusOfFD(shape, faultDomain string) string {
	if r == nil {
		return ""
	}
	for _, a := range r.ShapeAvailabilities {
		if a.InstanceShape == shape && a.FaultDomain == faultDomain {
			return a.AvailabilityStatus
		}
	}
	return ""
}

// CountOfFD 返回某个规格在指定故障域的可用数量，找不到时返回 0。
func (r *CapacityReport) CountOfFD(shape, faultDomain string) int64 {
	if r == nil {
		return 0
	}
	for _, a := range r.ShapeAvailabilities {
		if a.InstanceShape == shape && a.FaultDomain == faultDomain {
			return a.AvailableCount
		}
	}
	return 0
}

// FaultDomainAvailabilities 返回某个规格在各故障域的结果，按故障域名排序。
//
// 注意：实测里不带 faultDomain 的查询并不总按故障域逐行返回——有时只回
// 一行且 faultDomain 为空（2026-12-08 现网观察）。需要分行时调用方应先
// 调 HasFaultDomainRows 判断，缺行时再逐个故障域补查（见 handleProbeCapacity）。
// 带了 faultDomain 则只返回那一行。
// 调用方不要自己再按行拼 AD 级状态：StatusOf 仍是 AD 级的唯一口径。
func (r *CapacityReport) FaultDomainAvailabilities(shape string) []CapacityShapeAvailability {
	if r == nil {
		return nil
	}
	out := make([]CapacityShapeAvailability, 0, len(r.ShapeAvailabilities))
	for _, a := range r.ShapeAvailabilities {
		if a.InstanceShape == shape {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].FaultDomain < out[j].FaultDomain })
	return out
}

// HasFaultDomainRows 判断报告里是否已有按故障域分行的结果。
//
// 只有 faultDomain 非空的行才算分行：单行空 faultDomain 的报告（实测中
// 不带 faultDomain 的查询常这样返回）不能当分行用。
func (r *CapacityReport) HasFaultDomainRows(shape string) bool {
	if r == nil {
		return false
	}
	for _, a := range r.ShapeAvailabilities {
		if a.InstanceShape == shape && a.FaultDomain != "" {
			return true
		}
	}
	return false
}

// MergeFaultDomainRows 从若干份逐故障域的报告里各取该规格的一行，按
// FD-1/2/3 的顺序拼成分行结果。某份报告里没有该规格（或为 nil）时跳过
// 那一行，不补空行——调用方据此判断补查是否拿到了可用数据。
func MergeFaultDomainRows(shape string, reports ...*CapacityReport) []CapacityShapeAvailability {
	out := make([]CapacityShapeAvailability, 0, len(reports))
	for _, r := range reports {
		if r == nil {
			continue
		}
		for _, a := range r.ShapeAvailabilities {
			if a.InstanceShape == shape && a.FaultDomain != "" {
				out = append(out, a)
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].FaultDomain < out[j].FaultDomain })
	return out
}

// CapacityStatusText 把状态码翻成给人看的短语。
func CapacityStatusText(status string) string {
	switch status {
	case CapacityAvailable:
		return i18n.M("oci.cap.available")
	case CapacityOutOfHost:
		return i18n.M("oci.cap.out")
	case CapacityHardwareNotSupported:
		return i18n.M("oci.cap.no_hardware")
	case "":
		return i18n.M("oci.cap.unknown")
	default:
		return status
	}
}
