package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tsic404/kos-sdk/packaging"

	"github.com/tsic404/kos-devicemanager/pkg/devicemanager"
)

// TestRun__WritesTheArchiveAndDigest checks the product's packaging entry: the
// archive it writes verifies against the digest it reports (SDK-C-1, SDK-C-4).
func TestRun__WritesTheArchiveAndDigest(t *testing.T) {
	directory := t.TempDir()
	if err := run(directory); err != nil {
		t.Fatalf("run the packaging entry: %v", err)
	}
	path := filepath.Join(directory, devicemanager.Identifier+"-"+devicemanager.Version+".tar.gz")
	archive, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the archive: %v", err)
	}
	digest, err := os.ReadFile(path + ".digest")
	if err != nil {
		t.Fatalf("read the digest: %v", err)
	}
	pkg, built, err := devicemanager.Build(nil)
	if err != nil {
		t.Fatalf("build the package: %v", err)
	}
	if string(digest) != string(pkg.Digest)+"\n" {
		t.Fatalf("digest file = %q, want %q", digest, pkg.Digest)
	}
	if string(archive) != string(built) {
		t.Fatal("the written archive differs from the package the entry built")
	}
	if _, err := packaging.Verify(archive, pkg.Digest); err != nil {
		t.Fatalf("verify the written archive: %v", err)
	}
}

// TestRun__FailsWhenTheOutputPathIsAFile checks that an output path that is a
// file is reported instead of silently skipping the package.
func TestRun__FailsWhenTheOutputPathIsAFile(t *testing.T) {
	directory := t.TempDir()
	output := filepath.Join(directory, "out")
	if err := os.WriteFile(output, []byte("x"), 0o644); err != nil {
		t.Fatalf("create the file at the output path: %v", err)
	}
	if err := run(output); err == nil {
		t.Fatal("run wrote a package to an output path that is a file")
	}
}

// TestRun__FailsWhenTheArchiveCannotBeWritten checks the archive write failure
// path: the digest is not written as if the package existed.
func TestRun__FailsWhenTheArchiveCannotBeWritten(t *testing.T) {
	directory := t.TempDir()
	archive := filepath.Join(directory, devicemanager.Identifier+"-"+devicemanager.Version+".tar.gz")
	if err := os.MkdirAll(archive, 0o755); err != nil {
		t.Fatalf("create a directory at the archive path: %v", err)
	}
	if err := run(directory); err == nil {
		t.Fatal("run reported success while the archive could not be written")
	}
}

// TestRun__FailsWhenTheDigestCannotBeWritten checks the digest write failure
// path.
func TestRun__FailsWhenTheDigestCannotBeWritten(t *testing.T) {
	directory := t.TempDir()
	digest := filepath.Join(directory, devicemanager.Identifier+"-"+devicemanager.Version+".tar.gz.digest")
	if err := os.MkdirAll(digest, 0o755); err != nil {
		t.Fatalf("create a directory at the digest path: %v", err)
	}
	if err := run(directory); err == nil {
		t.Fatal("run reported success while the digest could not be written")
	}
}
