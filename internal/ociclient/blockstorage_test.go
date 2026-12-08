package ociclient

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func testBackupClient(t *testing.T, srv *httptest.Server) *Client {
	t.Helper()
	target, _ := url.Parse(srv.URL)
	c, err := New(testCreds(t, testKey(t)),
		WithHTTPClient(&http.Client{Transport: redirectTransport{target}}),
		WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestCreateBootVolumeBackupSendsFull 锁住三点：路径、type 必须是 FULL
// （不填默认是增量）、响应字段能解析。
func TestCreateBootVolumeBackupSendsFull(t *testing.T) {
	var gotPath, gotMethod string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMethod = r.URL.Path, r.Method
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id": "ocid1.bootvolumebackup.oc1..aaaabackup",
			"displayName": "inst-1-20261208-1800",
			"compartmentId": "ocid1.tenancy.oc1..aaaatenancy",
			"bootVolumeId": "ocid1.bootvolume.oc1..aaaabv",
			"lifecycleState": "REQUEST_RECEIVED",
			"sizeInGBs": 50, "uniqueSizeInGBs": 12,
			"type": "FULL", "sourceType": "MANUAL",
			"timeCreated": "2026-12-08T10:00:00Z",
			"timeRequestReceived": "2026-12-08T10:00:00Z"
		}`))
	}))
	defer srv.Close()

	out, err := testBackupClient(t, srv).CreateBootVolumeBackup(
		context.Background(), "ap-tokyo-1",
		"ocid1.bootvolume.oc1..aaaabv", "inst-1-20261208-1800")
	if err != nil {
		t.Fatalf("CreateBootVolumeBackup 失败: %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != "/20160918/bootVolumeBackups" {
		t.Errorf("请求 = %s %s，期望 POST /20160918/bootVolumeBackups", gotMethod, gotPath)
	}
	if gotBody["type"] != "FULL" {
		t.Errorf("type = %v，期望 FULL", gotBody["type"])
	}
	if gotBody["bootVolumeId"] != "ocid1.bootvolume.oc1..aaaabv" {
		t.Errorf("bootVolumeId = %v", gotBody["bootVolumeId"])
	}
	if out.ID == "" || out.LifecycleState != "REQUEST_RECEIVED" || out.SizeInGBs != 50 || out.UniqueSizeInGBs != 12 {
		t.Errorf("响应解析不对: %+v", out)
	}
}

// TestListBootVolumeBackupsQuery 锁住列表的查询参数与分页解析。
func TestListBootVolumeBackupsQuery(t *testing.T) {
	var gotPath string
	var gotQuery url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{"id":"ocid1.bootvolumebackup.oc1..aaaa1","displayName":"b1","compartmentId":"ocid1.tenancy.oc1..aaaatenancy","bootVolumeId":"ocid1.bootvolume.oc1..aaaabv","lifecycleState":"AVAILABLE","sizeInGBs":50,"uniqueSizeInGBs":12,"type":"FULL","sourceType":"MANUAL","timeCreated":"2026-12-08T10:00:00Z","timeRequestReceived":"2026-12-08T10:00:00Z"},
			{"id":"ocid1.bootvolumebackup.oc1..aaaa2","displayName":"b2","compartmentId":"ocid1.tenancy.oc1..aaaatenancy","bootVolumeId":"ocid1.bootvolume.oc1..aaaabv","lifecycleState":"CREATING","sizeInGBs":50,"uniqueSizeInGBs":0,"type":"FULL","sourceType":"MANUAL","timeCreated":"2026-12-08T09:00:00Z","timeRequestReceived":"2026-12-08T09:00:00Z"}
		]`))
	}))
	defer srv.Close()

	out, err := testBackupClient(t, srv).ListBootVolumeBackups(
		context.Background(), "ap-tokyo-1",
		"ocid1.tenancy.oc1..aaaatenancy", "ocid1.bootvolume.oc1..aaaabv")
	if err != nil {
		t.Fatalf("ListBootVolumeBackups 失败: %v", err)
	}
	if gotPath != "/20160918/bootVolumeBackups" {
		t.Errorf("请求路径 = %q", gotPath)
	}
	if gotQuery.Get("compartmentId") != "ocid1.tenancy.oc1..aaaatenancy" ||
		gotQuery.Get("bootVolumeId") != "ocid1.bootvolume.oc1..aaaabv" ||
		gotQuery.Get("sortBy") != "TIMECREATED" || gotQuery.Get("sortOrder") != "DESC" {
		t.Errorf("查询参数不对: %v", gotQuery)
	}
	if len(out) != 2 || out[0].DisplayName != "b1" || out[1].LifecycleState != "CREATING" {
		t.Errorf("列表解析不对: %+v", out)
	}
}

// TestDeleteBootVolumeBackup 锁住删除的路径与方法。
func TestDeleteBootVolumeBackup(t *testing.T) {
	var gotPath, gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMethod = r.URL.Path, r.Method
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	err := testBackupClient(t, srv).DeleteBootVolumeBackup(
		context.Background(), "ap-tokyo-1", "ocid1.bootvolumebackup.oc1..aaaa1")
	if err != nil {
		t.Fatalf("DeleteBootVolumeBackup 失败: %v", err)
	}
	if gotMethod != http.MethodDelete ||
		gotPath != "/20160918/bootVolumeBackups/ocid1.bootvolumebackup.oc1..aaaa1" {
		t.Errorf("请求 = %s %s", gotMethod, gotPath)
	}
}

// TestCreateVolumeBackupSendsFull 数据盘备份与引导卷同一套路，
// 只是路径与来源卷字段不同。
func TestCreateVolumeBackupSendsFull(t *testing.T) {
	var gotPath string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id": "ocid1.volumebackup.oc1..aaaavb",
			"displayName": "data-1-20261208-1800",
			"compartmentId": "ocid1.tenancy.oc1..aaaatenancy",
			"volumeId": "ocid1.volume.oc1..aaaavol",
			"lifecycleState": "REQUEST_RECEIVED",
			"sizeInGBs": 100, "uniqueSizeInGBs": 0,
			"type": "FULL", "sourceType": "MANUAL",
			"timeCreated": "2026-12-08T10:00:00Z",
			"timeRequestReceived": "2026-12-08T10:00:00Z"
		}`))
	}))
	defer srv.Close()

	out, err := testBackupClient(t, srv).CreateVolumeBackup(
		context.Background(), "ap-tokyo-1",
		"ocid1.volume.oc1..aaaavol", "data-1-20261208-1800")
	if err != nil {
		t.Fatalf("CreateVolumeBackup 失败: %v", err)
	}
	if gotPath != "/20160918/volumeBackups" {
		t.Errorf("请求路径 = %q，期望 /20160918/volumeBackups", gotPath)
	}
	if gotBody["type"] != "FULL" || gotBody["volumeId"] != "ocid1.volume.oc1..aaaavol" {
		t.Errorf("请求体不对: %v", gotBody)
	}
	if out.ID == "" || out.VolumeID != "ocid1.volume.oc1..aaaavol" {
		t.Errorf("响应解析不对: %+v", out)
	}
}
