package controller

import (
	"archive/zip"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// A system backup is archived and unpacked by the longhorn-manager that owns
// it, on Linux or Windows; the Windows image has no zip or unzip binary.
func TestSystemBackupArchiveRoundTripsWithoutZipBinaries(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	root := t.TempDir()
	dir := filepath.Join(root, "e2e-test-cd47a8b2")
	files := map[string]string{
		"metadata.yaml":                         "longhornVersion: v1.13.0\n",
		"yamls/longhorn/settings.yaml":          "kind: SettingList\n",
		"yamls/kubernetes/serviceaccounts.yaml": "kind: ServiceAccountList\n",
	}
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	archive := filepath.Join(root, "e2e-test-cd47a8b2.zip")
	if err := archiveSystemBackup(dir, archive); err != nil {
		t.Fatalf("archive: %v", err)
	}

	r, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	var entries []string
	for _, f := range r.File {
		if !f.FileInfo().IsDir() {
			entries = append(entries, f.Name)
		}
	}
	_ = r.Close()
	sort.Strings(entries)
	want := []string{
		"e2e-test-cd47a8b2/metadata.yaml",
		"e2e-test-cd47a8b2/yamls/kubernetes/serviceaccounts.yaml",
		"e2e-test-cd47a8b2/yamls/longhorn/settings.yaml",
	}
	if len(entries) != len(want) {
		t.Fatalf("archive entries %v, want %v", entries, want)
	}
	for i := range want {
		if entries[i] != want[i] {
			t.Fatalf("archive entries %v, want %v", entries, want)
		}
	}

	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := unpackSystemBackup(archive); err != nil {
		t.Fatalf("unpack: %v", err)
	}
	for name, content := range files {
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			t.Fatalf("unpacked %s: %v", name, err)
		}
		if string(got) != content {
			t.Errorf("unpacked %s = %q, want %q", name, got, content)
		}
	}
}

// Unpacking never writes outside the archive's directory.
func TestUnpackSystemBackupRejectsEscapingEntries(t *testing.T) {
	root := t.TempDir()
	archive := filepath.Join(root, "evil.zip")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	if _, err := w.Create("../escaped.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := unpackSystemBackup(archive); err == nil {
		t.Error("unpacking an entry outside the archive's directory succeeded")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "escaped.yaml")); !os.IsNotExist(err) {
		t.Errorf("escaping entry was written: %v", err)
	}
}

// System backups that Linux managers archived with zip -r unpack the same way.
func TestUnpackSystemBackupMadeByZipBinary(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "system-backup-zip-r.zip"))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	archive := filepath.Join(root, "sb-made-by-zip.zip")
	if err := os.WriteFile(archive, data, 0644); err != nil {
		t.Fatal(err)
	}
	if err := unpackSystemBackup(archive); err != nil {
		t.Fatalf("unpack: %v", err)
	}
	for name, content := range map[string]string{
		"sb-made-by-zip/metadata.yaml":                "longhornVersion: v1.13.0\n",
		"sb-made-by-zip/yamls/longhorn/settings.yaml": "kind: SettingList\n",
	} {
		got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			t.Fatalf("unpacked %s: %v", name, err)
		}
		if string(got) != content {
			t.Errorf("unpacked %s = %q, want %q", name, got, content)
		}
	}
}
