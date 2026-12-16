package backup

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestStoreRotationIsolationAndPermissions(t *testing.T) {
	root := t.TempDir()
	s := Store{Dir: filepath.Join(root, "one", "backups")}
	other := Store{Dir: filepath.Join(root, "other", "backups")}
	var newest Info
	for i := range 12 {
		d, _ := Export(testProfile(), nil, nil, true)
		d.CreatedAt = time.Now().Add(time.Duration(i) * time.Second)
		var err error
		newest, err = s.Save(d, "before test change")
		if err != nil {
			t.Fatal(err)
		}
	}
	list, err := s.List()
	if err != nil || len(list) != Keep || list[0].ID != newest.ID {
		t.Fatal("rotation failed", err)
	}
	if v, err := other.List(); err != nil || len(v) != 0 {
		t.Fatal("home isolation failed")
	}
	d, err := s.Read(newest.ID)
	if err != nil || d.Profile.Proxies[0].Password != "fixture-password" {
		t.Fatal("full recovery point lost configuration")
	}
	if runtime.GOOS != "windows" {
		st, _ := os.Stat(s.Dir)
		if st.Mode().Perm() != 0700 {
			t.Fatal("directory permissions")
		}
		st, _ = os.Stat(filepath.Join(s.Dir, newest.ID+".json"))
		if st.Mode().Perm() != 0600 {
			t.Fatal("file permissions")
		}
	}
	if _, err := s.Read("../outside"); err == nil {
		t.Fatal("path traversal accepted")
	}
}
func TestStoreRefusesSymlinksAndExportOverwrite(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "export.json")
	if err := WriteFile(p, []byte("old")); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(p, []byte("new")); err == nil {
		t.Fatal("export overwrote existing file")
	}
	if b, _ := os.ReadFile(p); string(b) != "old" {
		t.Fatal("original changed")
	}
	if runtime.GOOS == "windows" {
		return
	}
	dir := filepath.Join(root, "real")
	os.Mkdir(dir, 0700)
	linked := filepath.Join(root, "link")
	if err := os.Symlink(dir, linked); err != nil {
		t.Fatal(err)
	}
	s := Store{Dir: linked}
	d, _ := Export(testProfile(), nil, nil, true)
	if _, err := s.Save(d, "test"); err == nil {
		t.Fatal("symlink directory accepted")
	}
	s = Store{Dir: dir}
	id := ID()
	os.Symlink(p, filepath.Join(dir, id+".json"))
	if _, err := s.Read(id); err == nil {
		t.Fatal("symlink recovery point accepted")
	}
}

func TestNewestWrittenRecoveryPointSurvivesClockAdjustment(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "backups")}
	for i := range Keep {
		d, _ := Export(testProfile(), nil, nil, true)
		d.CreatedAt = time.Now().Add(time.Duration(i+1) * time.Hour)
		if _, err := s.Save(d, "future fixture"); err != nil {
			t.Fatal(err)
		}
	}
	d, _ := Export(testProfile(), nil, nil, true)
	info, err := s.Save(d, "current fixture")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(info.ID); err != nil {
		t.Fatal("the new recovery point was pruned")
	}
	if list, err := s.List(); err != nil || len(list) != Keep {
		t.Fatal("rotation failed")
	}
}

// A damaged file is skipped and reported, never counted or removed, and
// does not stop retention of the others.
func TestStoreSkipsUnreadableFiles(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "backups"), Keep: 2}
	for i := range 3 {
		d, _ := Export(testProfile(), nil, nil, true)
		d.CreatedAt = time.Now().Add(time.Duration(i) * time.Second)
		if _, err := s.Save(d, "test"); err != nil {
			t.Fatal(err)
		}
	}
	bad := "0123456789abcdef0123456789abcdef"
	if err := os.WriteFile(filepath.Join(s.Dir, bad+".json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	d, _ := Export(testProfile(), nil, nil, true)
	if _, err := s.Save(d, "test"); err != nil {
		t.Fatal(err)
	}
	list, unreadable, err := s.Scan()
	if err != nil || len(list) != 2 || len(unreadable) != 1 || unreadable[0] != bad {
		t.Fatalf("scan: %d listed, unreadable %v, %v", len(list), unreadable, err)
	}
	if s.Count() != 2 { // the unreadable file is not counted
		t.Fatalf("count %d", s.Count())
	}
	if _, err := os.Stat(filepath.Join(s.Dir, bad+".json")); err != nil {
		t.Fatal("the damaged file was removed")
	}
}
