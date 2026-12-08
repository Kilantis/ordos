package corpus

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/google/uuid"
)

type indexMark struct {
	Epoch       string `json:"epoch"`
	Fingerprint string `json:"fingerprint"`
	Checkpoint  int64  `json:"checkpoint"`
	Batch       string `json:"batch,omitempty"`
}

func (e *Engine) lockIndex() error {
	if e.lock != nil {
		return nil
	}
	if err := os.MkdirAll(e.options.Path, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(e.options.Path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("entry index path must be a directory")
	}
	lock, err := os.OpenFile(filepath.Join(e.options.Path, "index.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return fmt.Errorf("another process owns the entry index: %w", err)
	}
	entries, err := os.ReadDir(e.options.Path)
	if err == nil {
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasPrefix(entry.Name(), ".manifest-") {
				if err = os.Remove(filepath.Join(e.options.Path, entry.Name())); err != nil {
					break
				}
			}
		}
	}
	if err != nil {
		lock.Close()
		return err
	}
	e.lock = lock
	return nil
}

func (e *Engine) writeMark(snapshot IndexSnapshot, batch string) error {
	data, err := json.Marshal(indexMark{Epoch: snapshot.Epoch, Fingerprint: snapshot.Fingerprint, Checkpoint: snapshot.Checkpoint, Batch: batch})
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(e.options.Path, ".manifest-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), filepath.Join(e.options.Path, "manifest.json")); err != nil {
		return err
	}
	directory, err := os.Open(e.options.Path)
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}

func (e *Engine) readMark() (indexMark, error) {
	var mark indexMark
	file, err := os.Open(filepath.Join(e.options.Path, "manifest.json"))
	if err != nil {
		return mark, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 4097))
	if err != nil {
		return mark, err
	}
	if len(data) > 4096 {
		return mark, errors.New("entry index manifest is too large")
	}
	err = json.Unmarshal(data, &mark)
	if err == nil && (mark.Epoch == "" || mark.Fingerprint == "" || mark.Checkpoint < 0) {
		err = errors.New("invalid entry index manifest")
	}
	return mark, err
}

func (e *Engine) ensureIndex() error {
	if e.options.InitializationError != nil {
		return e.options.InitializationError
	}
	if err := e.lockIndex(); err != nil {
		return err
	}
	snapshot, err := e.store.IndexSnapshot(e.ctx)
	if err != nil {
		return err
	}
	e.mu.RLock()
	restart := e.restart
	e.mu.RUnlock()
	if e.index != nil && !snapshot.ResetRequested && !restart {
		return nil
	}
	if e.index != nil {
		if err := e.dropIndex(); err != nil {
			return err
		}
	}
	mark, markError := e.readMark()
	info, pathError := os.Lstat(e.indexPath())
	rebuild := snapshot.ResetRequested || snapshot.Epoch == "" || snapshot.Fingerprint != e.options.Fingerprint || markError != nil || pathError != nil || !info.IsDir()
	if !rebuild {
		rebuild = mark.Epoch != snapshot.Epoch || mark.Fingerprint != snapshot.Fingerprint
		if mark.Batch == "" {
			rebuild = rebuild || mark.Checkpoint != snapshot.Checkpoint
		} else {
			pending := mark.Batch == snapshot.PendingBatch && mark.Checkpoint == snapshot.Checkpoint
			acknowledged := mark.Batch == snapshot.LastBatch && mark.Checkpoint == snapshot.Checkpoint-1
			rebuild = rebuild || (!pending && !acknowledged)
		}
	}
	if rebuild {
		if err := os.RemoveAll(e.indexPath()); err != nil {
			return err
		}
		snapshot, err = e.store.ResetIndex(e.ctx, uuid.NewString(), e.options.Fingerprint)
		if err != nil {
			return err
		}
		if err := e.writeMark(snapshot, ""); err != nil {
			return err
		}
	} else if mark.Batch != "" && mark.Batch == snapshot.LastBatch && mark.Checkpoint == snapshot.Checkpoint-1 {
		if err := e.writeMark(snapshot, ""); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(e.indexPath(), 0700); err != nil {
		return err
	}
	index, err := e.options.OpenIndex(e.indexPath())
	if err != nil {
		return err
	}
	e.mu.Lock()
	e.index = index
	e.ready = false
	e.mu.Unlock()
	if snapshot.PendingBatch != "" {
		if err := e.writeMark(snapshot, snapshot.PendingBatch); err != nil {
			return err
		}
		ids, err := e.store.PendingPoints(e.ctx, snapshot.PendingBatch)
		if err != nil {
			return err
		}
		if err := deletePoints(e.ctx, index, ids); err != nil {
			return err
		}
		if err := index.Flush(); err != nil {
			return err
		}
		if err := e.store.RecoverIndex(e.ctx, snapshot.PendingBatch); err != nil {
			return err
		}
		snapshot.Checkpoint++
		if err := e.writeMark(snapshot, ""); err != nil {
			return err
		}
	}
	e.mu.Lock()
	e.ready = !snapshot.Rebuilding
	e.indexError = ""
	e.restart = false
	e.mu.Unlock()
	return nil
}
