package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"ocicore/internal/i18n"
	"ocicore/internal/ociclient"
	"ocicore/internal/store"
)

// FreeBackupLimit 是免费账号每个租户的卷备份名额（启动盘 + 数据盘合算）。
// 付费租户的上限更高，但本面板的三个账号都是免费号；真超了 Oracle 也会直接拒绝。
const FreeBackupLimit = 5

// backupQuota 是账号维度的备份名额占用。
type backupQuota struct {
	Used          int `json:"used"`
	Limit         int `json:"limit"`
	BootBackups   int `json:"bootBackups"`
	VolumeBackups int `json:"volumeBackups"`
}

// accountBackup 是存储页“备份”标签里的一行：启动盘与数据盘备份合在一起列。
type accountBackup struct {
	ID              string    `json:"id"`
	Kind            string    `json:"kind"` // boot | volume
	DisplayName     string    `json:"displayName"`
	VolumeID        string    `json:"volumeId"`
	VolumeName      string    `json:"volumeName"`
	LifecycleState  string    `json:"lifecycleState"`
	SizeInGBs       int64     `json:"sizeInGBs"`
	UniqueSizeInGBs int64     `json:"uniqueSizeInGBs"`
	Type            string    `json:"type"`
	TimeCreated     time.Time `json:"timeCreated"`
}

// backupInstanceTarget 从缓存里取实例，再取它的账号客户端。
// 备份接口按实例寻址，不信任查询串里的 accountId。
func (s *Server) backupInstanceTarget(w http.ResponseWriter, r *http.Request) (*ociclient.Client, *store.Account, *store.Instance, bool) {
	inst, err := s.st.GetInstance(r.Context(), r.PathValue("id"))
	if err != nil {
		writeInstanceError(w, err)
		return nil, nil, nil, false
	}
	client, acc, err := s.conns.ForID(r.Context(), inst.AccountID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", i18n.M("api.account_not_found"))
		} else {
			writeError(w, http.StatusBadGateway, "credentials", err.Error())
		}
		return nil, nil, nil, false
	}
	return client, acc, inst, true
}

// backupQuota 数一个账号在该区域已用的备份名额：启动盘 + 数据盘合算，
// 已删除（TERMINATED）的不占名额。
func (s *Server) backupQuota(ctx context.Context, client *ociclient.Client, region, compartmentID string) (backupQuota, error) {
	boots, err := client.ListBootVolumeBackups(ctx, region, compartmentID, "")
	if err != nil {
		return backupQuota{}, err
	}
	vols, err := client.ListVolumeBackups(ctx, region, compartmentID, "")
	if err != nil {
		return backupQuota{}, err
	}
	q := backupQuota{Limit: FreeBackupLimit}
	for _, b := range boots {
		if b.LifecycleState == "TERMINATED" {
			continue
		}
		q.BootBackups++
	}
	for _, v := range vols {
		if v.LifecycleState == "TERMINATED" {
			continue
		}
		q.VolumeBackups++
	}
	q.Used = q.BootBackups + q.VolumeBackups
	return q, nil
}

// ---- 实例启动盘备份 ----

func (s *Server) handleListInstanceBackups(w http.ResponseWriter, r *http.Request) {
	client, acc, inst, ok := s.backupInstanceTarget(w, r)
	if !ok {
		return
	}
	backups := make([]ociclient.BootVolumeBackup, 0)
	if inst.BootVolumeID != "" {
		var err error
		backups, err = client.ListBootVolumeBackups(r.Context(), inst.Region, acc.CompartmentOCID, inst.BootVolumeID)
		if err != nil {
			writeOCIError(w, err)
			return
		}
	}
	quota, err := s.backupQuota(r.Context(), client, inst.Region, acc.CompartmentOCID)
	if err != nil {
		writeOCIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"backups": backups, "quota": quota})
}

// createBackupRequest 是创建备份的请求体。名字不填就默认“实例名-日期时间”。
type createBackupRequest struct {
	DisplayName string `json:"displayName"`
}

func (s *Server) handleCreateInstanceBackup(w http.ResponseWriter, r *http.Request) {
	client, acc, inst, ok := s.backupInstanceTarget(w, r)
	if !ok {
		return
	}
	var req createBackupRequest
	if r.ContentLength != 0 && !decodeJSON(w, r, &req) {
		return
	}
	if inst.BootVolumeID == "" {
		writeError(w, http.StatusBadRequest, "no_boot_volume", i18n.M("api.backup_no_boot"))
		return
	}
	quota, err := s.backupQuota(r.Context(), client, inst.Region, acc.CompartmentOCID)
	if err != nil {
		writeOCIError(w, err)
		return
	}
	if quota.Used >= quota.Limit {
		writeError(w, http.StatusBadRequest, "backup_quota_full", i18n.M("api.backup_quota_full", quota.Limit))
		return
	}
	name := strings.TrimSpace(req.DisplayName)
	if name == "" {
		name = fmt.Sprintf("%s-%s", inst.DisplayName, time.Now().Format("20060102-1504"))
	}
	backup, err := client.CreateBootVolumeBackup(r.Context(), inst.Region, inst.BootVolumeID, name)
	if err != nil {
		writeOCIError(w, err)
		return
	}
	s.audit(s.actorOf(r), store.AuditEntry{
		Action: "boot_volume_backup_create", AccountID: inst.AccountID,
		Target: backup.DisplayName, Detail: inst.DisplayName,
	})
	writeJSON(w, http.StatusOK, map[string]any{"backup": backup})
}

func (s *Server) handleDeleteInstanceBackup(w http.ResponseWriter, r *http.Request) {
	client, acc, inst, ok := s.backupInstanceTarget(w, r)
	if !ok {
		return
	}
	backupID := r.PathValue("backupId")
	// 先确认这个备份确实属于这台实例的启动盘，再删——OCID 是猜不到的，
	// 但删错一台机器的备份没有挽回余地，多一次校验值得。
	name := ""
	if inst.BootVolumeID != "" {
		backups, err := client.ListBootVolumeBackups(r.Context(), inst.Region, acc.CompartmentOCID, inst.BootVolumeID)
		if err != nil {
			writeOCIError(w, err)
			return
		}
		found := false
		for _, b := range backups {
			if b.ID == backupID {
				found = true
				name = b.DisplayName
				break
			}
		}
		if !found {
			writeError(w, http.StatusNotFound, "not_found", i18n.M("api.backup_not_found"))
			return
		}
	}
	if err := client.DeleteBootVolumeBackup(r.Context(), inst.Region, backupID); err != nil {
		writeOCIError(w, err)
		return
	}
	s.audit(s.actorOf(r), store.AuditEntry{
		Action: "boot_volume_backup_delete", AccountID: inst.AccountID,
		Target: name, Detail: inst.DisplayName,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- 数据盘备份 ----

func (s *Server) handleListVolumeBackups(w http.ResponseWriter, r *http.Request) {
	client, acc, region, ok := s.resolveTarget(w, r)
	if !ok {
		return
	}
	volumeID := r.PathValue("id")
	backups, err := client.ListVolumeBackups(r.Context(), region, acc.CompartmentOCID, volumeID)
	if err != nil {
		writeOCIError(w, err)
		return
	}
	quota, err := s.backupQuota(r.Context(), client, region, acc.CompartmentOCID)
	if err != nil {
		writeOCIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"backups": backups, "quota": quota})
}

func (s *Server) handleCreateVolumeBackup(w http.ResponseWriter, r *http.Request) {
	client, acc, region, ok := s.resolveTarget(w, r)
	if !ok {
		return
	}
	var req createBackupRequest
	if r.ContentLength != 0 && !decodeJSON(w, r, &req) {
		return
	}
	volumeID := r.PathValue("id")
	vol, err := client.GetVolume(r.Context(), region, volumeID)
	if err != nil {
		writeOCIError(w, err)
		return
	}
	quota, err := s.backupQuota(r.Context(), client, region, acc.CompartmentOCID)
	if err != nil {
		writeOCIError(w, err)
		return
	}
	if quota.Used >= quota.Limit {
		writeError(w, http.StatusBadRequest, "backup_quota_full", i18n.M("api.backup_quota_full", quota.Limit))
		return
	}
	name := strings.TrimSpace(req.DisplayName)
	if name == "" {
		name = fmt.Sprintf("%s-%s", vol.DisplayName, time.Now().Format("20060102-1504"))
	}
	backup, err := client.CreateVolumeBackup(r.Context(), region, volumeID, name)
	if err != nil {
		writeOCIError(w, err)
		return
	}
	s.audit(s.actorOf(r), store.AuditEntry{
		Action: "volume_backup_create", AccountID: acc.ID,
		Target: backup.DisplayName, Detail: vol.DisplayName,
	})
	writeJSON(w, http.StatusOK, map[string]any{"backup": backup})
}

func (s *Server) handleDeleteVolumeBackup(w http.ResponseWriter, r *http.Request) {
	client, acc, region, ok := s.resolveTarget(w, r)
	if !ok {
		return
	}
	volumeID := r.PathValue("id")
	backupID := r.PathValue("backupId")
	backups, err := client.ListVolumeBackups(r.Context(), region, acc.CompartmentOCID, volumeID)
	if err != nil {
		writeOCIError(w, err)
		return
	}
	name := ""
	found := false
	for _, b := range backups {
		if b.ID == backupID {
			found = true
			name = b.DisplayName
			break
		}
	}
	if !found {
		writeError(w, http.StatusNotFound, "not_found", i18n.M("api.backup_not_found"))
		return
	}
	if err := client.DeleteVolumeBackup(r.Context(), region, backupID); err != nil {
		writeOCIError(w, err)
		return
	}
	s.audit(s.actorOf(r), store.AuditEntry{
		Action: "volume_backup_delete", AccountID: acc.ID,
		Target: name, Detail: volumeID,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleDeleteBootVolumeBackup 是存储页专用的删除路由：按引导卷 OCID 寻址，
// 不需要实例 ID（存储页的备份行里只有卷 OCID，没有实例 ID）。
func (s *Server) handleDeleteBootVolumeBackup(w http.ResponseWriter, r *http.Request) {
	client, acc, region, ok := s.resolveTarget(w, r)
	if !ok {
		return
	}
	bootVolumeID := r.PathValue("id")
	backupID := r.PathValue("backupId")
	backups, err := client.ListBootVolumeBackups(r.Context(), region, acc.CompartmentOCID, bootVolumeID)
	if err != nil {
		writeOCIError(w, err)
		return
	}
	name := ""
	found := false
	for _, b := range backups {
		if b.ID == backupID {
			found = true
			name = b.DisplayName
			break
		}
	}
	if !found {
		writeError(w, http.StatusNotFound, "not_found", i18n.M("api.backup_not_found"))
		return
	}
	if err := client.DeleteBootVolumeBackup(r.Context(), region, backupID); err != nil {
		writeOCIError(w, err)
		return
	}
	s.audit(s.actorOf(r), store.AuditEntry{
		Action: "boot_volume_backup_delete", AccountID: acc.ID,
		Target: name, Detail: bootVolumeID,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- 账号维度的备份总览（存储页“备份”标签） ----

func (s *Server) handleListAllBackups(w http.ResponseWriter, r *http.Request) {
	client, acc, region, ok := s.resolveTarget(w, r)
	if !ok {
		return
	}
	boots, err := client.ListBootVolumeBackups(r.Context(), region, acc.CompartmentOCID, "")
	if err != nil {
		writeOCIError(w, err)
		return
	}
	vols, err := client.ListVolumeBackups(r.Context(), region, acc.CompartmentOCID, "")
	if err != nil {
		writeOCIError(w, err)
		return
	}
	// 名字对照：备份里只有卷 OCID，列表里要显示卷名。查不到也不影响列表本身。
	names := map[string]string{}
	if bvs, err := client.ListBootVolumes(r.Context(), region, acc.CompartmentOCID, ""); err == nil {
		for _, v := range bvs {
			names[v.ID] = v.DisplayName
		}
	}
	if vs, err := client.ListVolumes(r.Context(), region, acc.CompartmentOCID); err == nil {
		for _, v := range vs {
			names[v.ID] = v.DisplayName
		}
	}
	out := make([]accountBackup, 0, len(boots)+len(vols))
	quota := backupQuota{Limit: FreeBackupLimit}
	for _, b := range boots {
		if b.LifecycleState == "TERMINATED" {
			continue
		}
		quota.BootBackups++
		out = append(out, accountBackup{
			ID: b.ID, Kind: "boot", DisplayName: b.DisplayName,
			VolumeID: b.BootVolumeID, VolumeName: names[b.BootVolumeID],
			LifecycleState: b.LifecycleState, SizeInGBs: b.SizeInGBs,
			UniqueSizeInGBs: b.UniqueSizeInGBs, Type: b.Type, TimeCreated: b.TimeCreated,
		})
	}
	for _, v := range vols {
		if v.LifecycleState == "TERMINATED" {
			continue
		}
		quota.VolumeBackups++
		out = append(out, accountBackup{
			ID: v.ID, Kind: "volume", DisplayName: v.DisplayName,
			VolumeID: v.VolumeID, VolumeName: names[v.VolumeID],
			LifecycleState: v.LifecycleState, SizeInGBs: v.SizeInGBs,
			UniqueSizeInGBs: v.UniqueSizeInGBs, Type: v.Type, TimeCreated: v.TimeCreated,
		})
	}
	quota.Used = quota.BootBackups + quota.VolumeBackups
	// 两类合在一起，按创建时间倒序重排。
	sort.Slice(out, func(i, j int) bool { return out[i].TimeCreated.After(out[j].TimeCreated) })
	writeJSON(w, http.StatusOK, map[string]any{"backups": out, "quota": quota})
}
