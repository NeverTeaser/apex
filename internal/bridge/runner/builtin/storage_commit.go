package builtin

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

func readRootFileBounded(wsRoot *os.Root, rel string, maxBytes int64) ([]byte, error) {
	f, err := wsRoot.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("file %q exceeds single-file limit (%d bytes)", rel, maxBytes)
	}
	return data, nil
}

func (t *ToolExecutor) execStorageCommit(ctx context.Context, m protocol.DownlinkMessage) (string, int) {
	var args StorageCommitArgs
	if err := json.Unmarshal([]byte(m.ToolArgs), &args); err != nil {
		return "invalid storage commit args: " + err.Error(), 1
	}
	maxSingle := cmp.Or(args.MaxSingleBytes, int64(defaultStorageMaxSingleBytes))
	maxTotal := cmp.Or(args.MaxTotalBytes, int64(defaultStorageMaxTotalBytes))
	maxFiles := cmp.Or(args.MaxFiles, defaultStorageMaxFiles)

	root := filepath.Clean(t.workspaceDir)
	wsRoot, err := os.OpenRoot(root)
	if err != nil {
		return fmt.Sprintf("scan workspace failed: %v", err), 1
	}
	defer wsRoot.Close()

	var (
		entries    []StorageSyncEntry
		totalBytes int64
		changedMap = map[string]string{}
		present    = map[string]bool{}
	)
	queue := []string{"."}
	for len(queue) > 0 {
		dir := queue[0]
		queue = queue[1:]
		dirEntries, rerr := fs.ReadDir(wsRoot.FS(), dir)
		if rerr != nil {
			continue
		}
		for _, d := range dirEntries {
			name := d.Name()
			rel := name
			if dir != "." {
				rel = dir + "/" + name
			}
			if d.IsDir() {
				if rel == ".ax" {
					continue
				}
				queue = append(queue, rel)
				continue
			}
			if d.Type()&os.ModeSymlink != 0 || !d.Type().IsRegular() {
				continue
			}
			if strings.HasPrefix(rel, ".ax/") || !pathMatchesMountScope(rel, args.MountPaths) {
				continue
			}
			info, ierr := d.Info()
			if ierr != nil {
				continue
			}
			if info.Size() > maxSingle {
				return fmt.Sprintf("file %q exceeds single-file limit (%d > %d bytes)", rel, info.Size(), maxSingle), 1
			}
			if len(entries) >= maxFiles {
				return fmt.Sprintf("workspace file count exceeds limit (%d files)", maxFiles), 1
			}
			if totalBytes+info.Size() > maxTotal {
				return fmt.Sprintf("workspace total size exceeds limit (%d bytes)", maxTotal), 1
			}
			sha, sz, herr := hashRootFileSHA256(wsRoot, rel)
			if herr != nil {
				return fmt.Sprintf("scan workspace failed: %v", herr), 1
			}
			if sz > maxSingle {
				return fmt.Sprintf("file %q exceeds single-file limit (%d > %d bytes)", rel, sz, maxSingle), 1
			}
			if totalBytes+sz > maxTotal {
				return fmt.Sprintf("workspace total size exceeds limit (%d bytes)", maxTotal), 1
			}
			totalBytes += sz
			present[rel] = true
			entries = append(entries, StorageSyncEntry{Path: rel, Size: sz, Mode: int(info.Mode().Perm()), SHA256: sha})
			if prevSHA, ok := args.Baseline[rel]; !ok || !strings.EqualFold(prevSHA, sha) {
				changedMap[sha] = rel
			}
		}
	}

	deletedAny := false
	for prevPath := range args.Baseline {
		if pathMatchesMountScope(prevPath, args.MountPaths) && !present[prevPath] {
			deletedAny = true
			break
		}
	}
	slices.SortFunc(entries, func(a, b StorageSyncEntry) int { return strings.Compare(a.Path, b.Path) })
	if len(changedMap) == 0 && !deletedAny {
		res, _ := json.Marshal(StorageCommitResult{Changed: false, TotalBytes: totalBytes, FileCount: len(entries), Entries: entries})
		return string(res), 0
	}

	upCtx, upCancel := context.WithCancel(ctx)
	defer upCancel()
	var (
		wg       sync.WaitGroup
		firstErr error
		errOnce  sync.Once
		sem      = make(chan struct{}, 3)
	)
	for sha, relPath := range changedMap {
		wg.Add(1)
		go func(blobSHA, rp string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-upCtx.Done():
				return
			}
			defer func() { <-sem }()
			raw, rerr := readRootFileBounded(wsRoot, rp, maxSingle)
			if rerr != nil {
				errOnce.Do(func() { firstErr = rerr; upCancel() })
				return
			}
			if uerr := t.uploadStorageBlob(upCtx, args.BlobUploadURL, blobSHA, raw); uerr != nil {
				errOnce.Do(func() { firstErr = uerr; upCancel() })
			}
		}(sha, relPath)
	}
	wg.Wait()
	if firstErr != nil {
		return fmt.Sprintf("upload changed blobs failed: %v", firstErr), 1
	}

	res, _ := json.Marshal(StorageCommitResult{Changed: true, UploadedBlobs: len(changedMap), TotalBytes: totalBytes, FileCount: len(entries), Entries: entries})
	return string(res), 0
}
