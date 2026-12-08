package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"ocicore/internal/capacitysvc"
	"ocicore/internal/i18n"
	"ocicore/internal/notify"
	"ocicore/internal/ociclient"
	"ocicore/internal/store"
)

// capacityWatchDTO 在监控项上补一个人话状态，省得前端各自再映射一遍。
type capacityWatchDTO struct {
	store.CapacityWatch
	StatusText string `json:"statusText"`
	// AvailabilityDomainShort 是给人看的简写（AD-1）。完整名仍然保留，
	// 调 OCI 接口一律用完整名——用简写去查会静默筛不到任何东西。
	AvailabilityDomainShort string `json:"availabilityDomainShort"`
}

func toCapacityDTO(w store.CapacityWatch) capacityWatchDTO {
	return capacityWatchDTO{
		CapacityWatch:           w,
		StatusText:              ociclient.CapacityStatusText(w.LastStatus),
		AvailabilityDomainShort: shortADName(w.AvailabilityDomain),
	}
}

// shortADName 把 xxxx:US-SANJOSE-1-AD-1 压成 AD-1。
func shortADName(ad string) string {
	if i := strings.LastIndex(strings.ToUpper(ad), "AD-"); i >= 0 {
		return ad[i:]
	}
	return ad
}

func (s *Server) handleListCapacityWatches(w http.ResponseWriter, r *http.Request) {
	watches, err := s.st.ListCapacityWatches(r.Context())
	if err != nil {
		writeStoreError(w, err)
		return
	}
	out := make([]capacityWatchDTO, 0, len(watches))
	for _, x := range watches {
		out = append(out, toCapacityDTO(x))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"watches":              out,
		"probeIntervalSeconds": int(capacitysvc.DefaultProbeInterval.Seconds()),
	})
}

type capacityWatchRequest struct {
	AccountID          string `json:"accountId"`
	Region             string `json:"region"`
	AvailabilityDomain string `json:"availabilityDomain"`
	// FaultDomain 是规范故障域名（FAULT-DOMAIN-1/2/3），空串表示整个可用域。
	FaultDomain string  `json:"faultDomain"`
	Shape       string  `json:"shape"`
	Ocpus       float64 `json:"ocpus"`
	MemoryGB    float64 `json:"memoryGb"`
}

func (s *Server) handleCreateCapacityWatch(w http.ResponseWriter, r *http.Request) {
	var req capacityWatchRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.AccountID == "" || req.Shape == "" {
		writeError(w, http.StatusBadRequest, "missing_fields", i18n.M("api.cap.need_account_shape"))
		return
	}

	_, acc, err := s.conns.ForID(r.Context(), req.AccountID)
	if err != nil {
		writeError(w, http.StatusBadGateway, "credentials", err.Error())
		return
	}

	fd, ok := ociclient.NormalizeFaultDomain(req.FaultDomain)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_fault_domain", i18n.M("api.cap.bad_fault_domain"))
		return
	}
	region := ociclient.NormalizeRegion(req.Region)
	if region == "" {
		region = acc.DefaultRegion
	}
	if strings.TrimSpace(req.AvailabilityDomain) == "" {
		writeError(w, http.StatusBadRequest, "missing_ad",
			i18n.M("api.cap.need_full_ad"))
		return
	}

	watch, err := s.st.CreateCapacityWatch(r.Context(), store.CapacityWatch{
		AccountID:          acc.ID,
		Region:             region,
		AvailabilityDomain: req.AvailabilityDomain,
		Shape:              req.Shape,
		Ocpus:              req.Ocpus,
		MemoryGB:           req.MemoryGB,
		FaultDomain:        fd,
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}

	user := userFrom(r.Context())
	_ = s.st.Audit(r.Context(), store.AuditEntry{
		UserID: user.ID, Action: "capacity_watch_create", AccountID: acc.ID,
		Target: req.Shape, Detail: capacityWatchDetail(region, req.AvailabilityDomain, fd),
		IP: s.clientIP(r),
	})
	writeJSON(w, http.StatusCreated, map[string]any{
		"watch":  toCapacityDTO(*watch),
		"notice": i18n.M("api.cap.watch_added"),
	})
}

// capacityWatchDetail 拼监控项的审计摘要，指定了故障域时带上它。
func capacityWatchDetail(region, ad, fd string) string {
	detail := region + " · " + shortADName(ad)
	if fd != "" {
		detail += " · " + fd
	}
	return detail
}

// handleProbeCapacity 立刻查一次，不落库。
//
// 手动查询用。加它是为了让人能先点一下看看返回对不对，
// 再决定要不要把自动化的东西打开——而不是一上来就有个循环在跑。
func (s *Server) handleProbeCapacity(w http.ResponseWriter, r *http.Request) {
	var req capacityWatchRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.AccountID == "" || req.Shape == "" {
		writeError(w, http.StatusBadRequest, "missing_fields", i18n.M("api.cap.need_account_shape"))
		return
	}

	client, acc, err := s.conns.ForID(r.Context(), req.AccountID)
	if err != nil {
		writeError(w, http.StatusBadGateway, "credentials", err.Error())
		return
	}
	fd, ok := ociclient.NormalizeFaultDomain(req.FaultDomain)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_fault_domain", i18n.M("api.cap.bad_fault_domain"))
		return
	}
	region := ociclient.NormalizeRegion(req.Region)
	if region == "" {
		region = acc.DefaultRegion
	}

	// 没指定可用域就把该区域全部查一遍——用户关心的是"这个区能不能开"，
	// 让他先去查一遍 AD 列表再挨个填，是把内部结构甩给使用者。
	ads := []string{req.AvailabilityDomain}
	if strings.TrimSpace(req.AvailabilityDomain) == "" {
		list, err := client.ListAvailabilityDomains(r.Context(), region, acc.CompartmentOCID)
		if err != nil {
			writeOCIError(w, err)
			return
		}
		ads = ads[:0]
		for _, a := range list {
			ads = append(ads, a.Name)
		}
	}

	// fdResult 是容量探查里一个故障域的结果。status 沿用已有的状态词汇
	//（AVAILABLE / OUT_OF_HOST_CAPACITY / HARDWARE_NOT_SUPPORTED）。
	type fdResult struct {
		FaultDomain string `json:"faultDomain"`
		Status      string `json:"status"`
		Count       int64  `json:"count"`
	}

	type adResult struct {
		AvailabilityDomain string `json:"availabilityDomain"`
		Short              string `json:"short"`
		Status             string `json:"status"`
		StatusText         string `json:"statusText"`
		AvailableCount     int64  `json:"availableCount"`
		// FaultDomains 是该可用域里各故障域的结果；指定了故障域时只有那一行。
		FaultDomains []fdResult `json:"faultDomains"`
		Error        string     `json:"error,omitempty"`
	}

	results := make([]adResult, 0, len(ads))
	for _, ad := range ads {
		row := adResult{AvailabilityDomain: ad, Short: shortADName(ad), FaultDomains: make([]fdResult, 0)}
		report, err := s.capacity.Probe(r.Context(), client,
			region, ad, req.Shape, req.Ocpus, req.MemoryGB, fd)
		if err != nil {
			// 单个 AD 失败不该让整次查询失败：其余 AD 的结果仍然有用，
			// 而且失败原因（比如权限）也需要原样让人看到。
			row.Error = ociclient.CapacityErrorText(err)
			row.StatusText = i18n.M("api.cap.query_failed")
		} else {
			row.Status = report.StatusOf(req.Shape)
			row.StatusText = ociclient.CapacityStatusText(row.Status)
			for _, a := range report.ShapeAvailabilities {
				if a.InstanceShape == req.Shape {
					row.AvailableCount = a.AvailableCount
					break
				}
			}
			rows := report.FaultDomainAvailabilities(req.Shape)
			if fd == "" && !report.HasFaultDomainRows(req.Shape) {
				// 不带故障域的查询实测只回一行且 faultDomain 为空（2026-12-08），
				// 「全部」视图会只剩一行没标签的「有容量」。逐个故障域补查一次，
				// 让「全部」恒为三行带标签的结果。补查失败时保留原样，不让整次
				// 查询失败；监控轮询与守候预检不走这里，仍用未指定故障域的
				// 整 AD 查询，整 AD 监控语义不变。
				if fanned := s.probeFaultDomainRows(r.Context(), client, region, ad, req); len(fanned) > 0 {
					rows = fanned
				}
			}
			for _, a := range rows {
				if fd != "" && a.FaultDomain != fd {
					continue
				}
				row.FaultDomains = append(row.FaultDomains, fdResult{
					FaultDomain: a.FaultDomain,
					Status:      a.AvailabilityStatus,
					Count:       a.AvailableCount,
				})
			}
		}
		results = append(results, row)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"region":  region,
		"shape":   req.Shape,
		"results": results,
		"notice":  i18n.M("api.cap.probe_notice"),
	})
}

// probeFaultDomainRows 逐个故障域查一次容量报告，拼出三行带标签的结果。
//
// 只有三份补查全部成功才返回结果；任一份失败返回 nil，调用方保留未指定
// 故障域那次查询的原样行——一次补查失败不该把整次手动查询变失败。
func (s *Server) probeFaultDomainRows(ctx context.Context, client *ociclient.Client,
	region, ad string, req capacityWatchRequest) []ociclient.CapacityShapeAvailability {
	reports := make([]*ociclient.CapacityReport, 0, 3)
	for _, f := range []string{ociclient.FaultDomain1, ociclient.FaultDomain2, ociclient.FaultDomain3} {
		report, err := s.capacity.Probe(ctx, client, region, ad, req.Shape, req.Ocpus, req.MemoryGB, f)
		if err != nil {
			return nil
		}
		reports = append(reports, report)
	}
	return ociclient.MergeFaultDomainRows(req.Shape, reports...)
}

func (s *Server) handleSetCapacityWatchEnabled(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	action := r.PathValue("action")

	var enabled bool
	switch action {
	case "enable":
		enabled = true
	case "disable":
		enabled = false
	default:
		writeError(w, http.StatusBadRequest, "bad_action", i18n.M("api.cap.bad_action"))
		return
	}

	watch, err := s.st.SetCapacityWatchEnabled(r.Context(), id, enabled)
	if errors.Is(err, store.ErrCapacityWatchNotFound) {
		writeError(w, http.StatusNotFound, "not_found", i18n.M("api.cap.watch_missing"))
		return
	}
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"watch": toCapacityDTO(*watch)})
}

func (s *Server) handleDeleteCapacityWatch(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.st.DeleteCapacityWatch(r.Context(), id); errors.Is(err, store.ErrCapacityWatchNotFound) {
		writeError(w, http.StatusNotFound, "not_found", i18n.M("api.cap.watch_missing"))
		return
	} else if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- 调度器接线 ----

// RunCapacityMonitor 启动容量监控轮询，直到 ctx 结束。
func (s *Server) RunCapacityMonitor(ctx context.Context) { s.capacity.Run(ctx) }

// onCapacityChange 只在状态真正变化时推通知。
//
// 从"没货"变成"有货"是唯一值得打扰用户的转变，措辞要克制：报告说有容量
// 不等于抢得到，把它写成"抢到了"会得到一个总是骗人的通知。
func (s *Server) onCapacityChange(ctx context.Context, w *store.CapacityWatch, prev string) {
	title := i18n.M("api.cap.changed_title", w.Shape)
	if w.LastStatus == ociclient.CapacityAvailable {
		title = i18n.M("api.cap.available_title", w.Shape)
	}
	s.notifier.Dispatch(ctx, notify.Message{
		Event: notify.EventCapacityChanged,
		Title: title,
		Body:  i18n.M("api.cap.changed_body"),
		Fields: map[string]string{
			i18n.M("f.region"): w.Region,
			i18n.M("f.ad"):     shortADName(w.AvailabilityDomain),
			i18n.M("f.shape"):  w.Shape,
			i18n.M("f.now"):    ociclient.CapacityStatusText(w.LastStatus),
			i18n.M("f.before"): ociclient.CapacityStatusText(prev),
		},
	})
}
