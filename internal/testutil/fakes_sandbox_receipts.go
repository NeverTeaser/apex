package testutil

import (
	"fmt"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

type UploadReceiptEntry struct {
	SizeBytes int64
	CreatedAt time.Time
}

func uploadReceiptKey(storageID, owner string, leaseGen int64) string {
	return fmt.Sprintf("%s|%s|%d", storageID, owner, leaseGen)
}

func (m *MemMeta) RecordStorageUploadedBlob(_ cx, storageID, owner string, leaseGen int64, sha string, sizeBytes int64) error {
	clean := strings.ToLower(strings.TrimSpace(sha))
	k := uploadReceiptKey(storageID, owner, leaseGen)
	m.Mu.Lock()
	if m.StorageUploadReceipts == nil {
		m.StorageUploadReceipts = map[string]map[string]UploadReceiptEntry{}
	}
	if m.StorageUploadReceipts[k] == nil {
		m.StorageUploadReceipts[k] = map[string]UploadReceiptEntry{}
	}
	m.StorageUploadReceipts[k][clean] = UploadReceiptEntry{
		SizeBytes: max(sizeBytes, 0),
		CreatedAt: time.Now().UTC(),
	}
	m.Mu.Unlock()
	return nil
}

func (m *MemMeta) ListStorageUploadedBlobs(_ cx, storageID, owner string, leaseGen int64) (map[string]int64, error) {
	k := uploadReceiptKey(storageID, owner, leaseGen)
	m.Mu.Lock()
	defer m.Mu.Unlock()
	src := m.StorageUploadReceipts[k]
	out := make(map[string]int64, len(src))
	for sha, entry := range src {
		out[sha] = entry.SizeBytes
	}
	return out, nil
}

func (m *MemMeta) DeleteStorageUploadedBlobs(_ cx, storageID, owner string, leaseGen int64) error {
	k := uploadReceiptKey(storageID, owner, leaseGen)
	m.Mu.Lock()
	delete(m.StorageUploadReceipts, k)
	m.Mu.Unlock()
	return nil
}

func (m *MemMeta) CleanupExpiredStorageUploadReceipts(_ cx, before time.Time) error {
	m.Mu.Lock()
	for k, entries := range m.StorageUploadReceipts {
		for sha, entry := range entries {
			if entry.CreatedAt.Before(before) {
				delete(entries, sha)
			}
		}
		if len(entries) == 0 {
			delete(m.StorageUploadReceipts, k)
		}
	}
	m.Mu.Unlock()
	return nil
}

func (m *MemMeta) RenewStorageWriteLock(_ cx, storageID, owner string, leaseGen int64, ttl time.Duration) (bool, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	sp, ok := m.StorageSpaces[storageID]
	if !ok || sp.WriterOwner != owner || sp.LeaseGen != leaseGen || sp.RecoveryState != "" {
		return false, nil
	}
	now := time.Now().UTC()
	exp := now.Add(ttl)
	sp.WriterExpiresAt = &exp
	sp.UpdatedAt = now
	m.StorageSpaces[storageID] = sp
	return true, nil
}

func (m *MemMeta) SetStorageRecoveryStateFenced(_ cx, storageID, owner string, expectedLeaseGen int64, state, sandboxTask, errMsg string) (bool, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	sp, ok := m.StorageSpaces[storageID]
	if !ok || sp.WriterOwner != owner || sp.LeaseGen != expectedLeaseGen {
		return false, nil
	}
	sp.RecoveryState = state
	sp.RecoverySandboxTask = sandboxTask
	sp.RecoveryError = errMsg
	if state != "" {
		sp.WarmSandboxTask = ""
		sp.WarmTemplateHash = ""
		sp.WarmVersion = 0
		sp.WarmLastUsedAt = nil
	}
	sp.UpdatedAt = time.Now().UTC()
	m.StorageSpaces[storageID] = sp
	return true, nil
}

func (m *MemMeta) UpdateStorageWarmSandboxFenced(_ cx, storageID, owner string, expectedLeaseGen int64, sandboxTask, templateHash string, version int64, lastUsed *time.Time) (bool, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	sp, ok := m.StorageSpaces[storageID]
	if !ok || sp.WriterOwner != owner || sp.LeaseGen != expectedLeaseGen || sp.RecoveryState != "" {
		return false, nil
	}
	sp.WarmSandboxTask = sandboxTask
	sp.WarmTemplateHash = templateHash
	sp.WarmVersion = version
	sp.WarmLastUsedAt = lastUsed
	sp.UpdatedAt = time.Now().UTC()
	m.StorageSpaces[storageID] = sp
	return true, nil
}

func (m *MemMeta) ListBoundStorageSandboxes(_ cx, ns string) ([]domain.StorageSpace, error) {
	if ns == "" {
		ns = "default"
	}
	return gList(&m.Mu, m.StorageSpaces, func(sp domain.StorageSpace) bool {
		return sp.Atespace == ns && (sp.WarmSandboxTask != "" || sp.RecoverySandboxTask != "")
	})
}

func (m *MemMeta) ClearStorageSandboxBindingByTask(_ cx, ns, sandboxTask string) error {
	if ns == "" {
		ns = "default"
	}
	m.Mu.Lock()
	defer m.Mu.Unlock()
	now := time.Now().UTC()
	for id, sp := range m.StorageSpaces {
		if sp.Atespace != ns {
			continue
		}
		changed := false
		if sp.WarmSandboxTask == sandboxTask {
			sp.WarmSandboxTask, sp.WarmTemplateHash, sp.WarmVersion, sp.WarmLastUsedAt = "", "", 0, nil
			changed = true
		}
		if sp.RecoverySandboxTask == sandboxTask {
			sp.RecoveryState, sp.RecoverySandboxTask, sp.RecoveryError = "", "", ""
			changed = true
		}
		if changed {
			sp.UpdatedAt = now
			m.StorageSpaces[id] = sp
		}
	}
	return nil
}

func (m *MemMeta) ListActiveSandboxExecutionTasks(_ cx, ns string) ([]string, error) {
	if ns == "" {
		ns = "default"
	}
	m.Mu.Lock()
	defer m.Mu.Unlock()
	seen := map[string]bool{}
	var out []string
	for _, e := range m.SandboxExecutions {
		if e.Atespace == ns && e.SandboxTask != "" && (e.Status == domain.SandboxExecQueued || e.Status == domain.SandboxExecRunning) && !seen[e.SandboxTask] {
			seen[e.SandboxTask] = true
			out = append(out, e.SandboxTask)
		}
	}
	return out, nil
}

func memRefExpired(refs int, refUpdated, lastUsed *time.Time, updatedAt, now time.Time) bool {
	if refs <= 0 {
		return true
	}
	ts := updatedAt
	if refUpdated != nil && !refUpdated.IsZero() {
		ts = *refUpdated
	} else if lastUsed != nil && !lastUsed.IsZero() {
		ts = *lastUsed
	}
	return !ts.IsZero() && now.Sub(ts) >= 30*time.Minute
}

func memSuspendingStale(state string, updatedAt, now time.Time) bool {
	return state != "suspending" || (!updatedAt.IsZero() && now.Sub(updatedAt) >= 3*time.Minute)
}

func (m *MemMeta) FinalizeIdleSessionSandbox(_ cx, ns, task, sid, sandboxTask string, clearBinding bool) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if ns == "" {
		ns = "default"
	}
	if sid == "" {
		sid = "default"
	}
	k := ns + "/" + task + "/" + sid
	l, ok := m.SessionSandboxes[k]
	if !ok || l.SandboxTaskName != sandboxTask || l.SandboxState != "suspending" {
		return nil
	}
	if clearBinding {
		delete(m.SessionSandboxes, k)
		return nil
	}
	l.SandboxState, l.SandboxActiveRefs, l.SandboxRefUpdatedAt, l.UpdatedAt = "suspended", 0, nil, time.Now().UTC()
	m.SessionSandboxes[k] = l
	return nil
}

func (m *MemMeta) RestoreSuspendingSessionSandbox(_ cx, ns, task, sid, sandboxTask string) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if ns == "" {
		ns = "default"
	}
	if sid == "" {
		sid = "default"
	}
	k := ns + "/" + task + "/" + sid
	if l, ok := m.SessionSandboxes[k]; ok && l.SandboxTaskName == sandboxTask && l.SandboxState == "suspending" {
		l.SandboxState, l.UpdatedAt = "running", time.Now().UTC()
		m.SessionSandboxes[k] = l
	}
	return nil
}
