package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"path/filepath"
	"testing"

	"ocicore/internal/cryptobox"
)

// TestCapacityWatchFaultDomainUniqueness 锁住"同一规格在不同故障域各有一条监控"。
//
// 唯一键含 fault_domain 之后，FD-1、FD-2 与整个 AD（空串）是三条独立的监控项；
// 重复添加同一条只返回已有行，不报错也不多建一行。
func TestCapacityWatchFaultDomainUniqueness(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	acc, err := st.CreateAccount(ctx, testAccount(t, "sin", "SIN", "fdtest"))
	if err != nil {
		t.Fatal(err)
	}
	base := CapacityWatch{
		AccountID:          acc.ID,
		Region:             "ap-singapore-1",
		AvailabilityDomain: "xxxx:AP-SINGAPORE-1-AD-1",
		Shape:              "VM.Standard.A1.Flex",
		Ocpus:              4,
		MemoryGB:           24,
	}

	fd1 := base
	fd1.FaultDomain = "FAULT-DOMAIN-1"
	w1, err := st.CreateCapacityWatch(ctx, fd1)
	if err != nil {
		t.Fatal(err)
	}
	fd2 := base
	fd2.FaultDomain = "FAULT-DOMAIN-2"
	w2, err := st.CreateCapacityWatch(ctx, fd2)
	if err != nil {
		t.Fatal(err)
	}
	if w1.ID == w2.ID {
		t.Error("FD-1 与 FD-2 的监控项应为不同行")
	}
	adWide, err := st.CreateCapacityWatch(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if adWide.ID == w1.ID || adWide.ID == w2.ID {
		t.Error("整个 AD 的监控项应与指定 FD 的监控项为不同行")
	}
	again, err := st.CreateCapacityWatch(ctx, fd1)
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != w1.ID {
		t.Error("重复添加同一 FD 的监控项应返回已有行")
	}
	all, err := st.ListCapacityWatches(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Errorf("监控项应为 3 条，实际 %d 条", len(all))
	}
	byFD := map[string]bool{}
	for _, w := range all {
		byFD[w.FaultDomain] = true
	}
	for _, want := range []string{"", "FAULT-DOMAIN-1", "FAULT-DOMAIN-2"} {
		if !byFD[want] {
			t.Errorf("缺少 faultDomain=%q 的监控项", want)
		}
	}
}

// TestCapacityWatchMigrationFromOldSchema 锁住旧库升级：没有 fault_domain 列的
// 旧表要在启动时重建成新结构，已有行原样保留且 fault_domain 为空串（整个 AD），
// 之后同一规格在指定 FD 下能新建监控项。
//
// 做法是先让应用自己建库、建一个真实账号，再把表降级成旧结构并塞一行旧数据，
// 模拟一次真实升级——旧行引用的账号必须真实存在，迁移拷数据时外键才放行，
// 这与线上库的情况一致（监控项一直以外键约束建在真实账号上）。
func TestCapacityWatchMigrationFromOldSchema(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "old.db")

	key := make([]byte, cryptobox.KeySize)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	box, err := cryptobox.New(key)
	if err != nil {
		t.Fatal(err)
	}
	st, err := Open(path, box)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	acc, err := st.CreateAccount(ctx, testAccount(t, "sin", "SIN", "fdmig"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// 把表降级成旧结构：删掉新表，按旧定义重建，再塞一行旧数据。
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = raw.Exec(`DROP TABLE capacity_watches`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = raw.Exec(`CREATE TABLE capacity_watches (
    id TEXT PRIMARY KEY,
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    region TEXT NOT NULL,
    availability_domain TEXT NOT NULL,
    shape TEXT NOT NULL,
    ocpus REAL NOT NULL DEFAULT 0,
    memory_gb REAL NOT NULL DEFAULT 0,
    enabled INTEGER NOT NULL DEFAULT 1,
    last_status TEXT NOT NULL DEFAULT '',
    last_count INTEGER NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    last_checked_at INTEGER NOT NULL DEFAULT 0,
    last_changed_at INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    UNIQUE(account_id, availability_domain, shape, ocpus, memory_gb)
  )`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = raw.Exec(`INSERT INTO capacity_watches
    (id, account_id, region, availability_domain, shape, ocpus, memory_gb,
     enabled, last_status, last_count, last_error, last_checked_at,
     last_changed_at, created_at, updated_at)
    VALUES ('watch-old', ?, 'ap-singapore-1', 'xxxx:AP-SINGAPORE-1-AD-1',
     'VM.Standard.A1.Flex', 4, 24, 1, 'OUT_OF_HOST_CAPACITY', 0, '', 1700000000,
     1700000000, 1700000000, 1700000000)`, acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	// 再次打开：迁移应自动完成。
	st, err = Open(path, box)
	if err != nil {
		t.Fatalf("打开旧库失败（迁移应自动完成）: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	all, err := st.ListCapacityWatches(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 {
		t.Fatalf("旧行应保留 1 条，实际 %d 条", len(all))
	}
	if all[0].ID != "watch-old" || all[0].FaultDomain != "" || all[0].LastStatus != "OUT_OF_HOST_CAPACITY" {
		t.Errorf("旧行迁移后内容不对：%+v", all[0])
	}

	// 同一规格在 FD-1 下新建监控项：旧唯一键会拦住这一条，新唯一键不应拦。
	_, err = st.CreateCapacityWatch(ctx, CapacityWatch{
		AccountID:          acc.ID,
		Region:             "ap-singapore-1",
		AvailabilityDomain: "xxxx:AP-SINGAPORE-1-AD-1",
		FaultDomain:        "FAULT-DOMAIN-1",
		Shape:              "VM.Standard.A1.Flex",
		Ocpus:              4,
		MemoryGB:           24,
	})
	if err != nil {
		t.Errorf("迁移后在 FD-1 下新建同规格监控项应成功：%v", err)
	}
	// 旧行（空串 FD）重复添加应返回旧行本身。
	again, err := st.CreateCapacityWatch(ctx, CapacityWatch{
		AccountID:          acc.ID,
		Region:             "ap-singapore-1",
		AvailabilityDomain: "xxxx:AP-SINGAPORE-1-AD-1",
		Shape:              "VM.Standard.A1.Flex",
		Ocpus:              4,
		MemoryGB:           24,
	})
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != "watch-old" {
		t.Errorf("重复添加旧行应返回 watch-old，实际 %q", again.ID)
	}
}
