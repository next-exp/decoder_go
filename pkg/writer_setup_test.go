package decoder

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestWriterGroupFailure(t *testing.T) {
	setTestConfiguration(t, Configuration{NoDB: true})
	for _, name := range []string{"Run", "RD", "Sensors", "Trigger"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "partial.h5")
			for attempt := 0; attempt < 3; attempt++ {
				// HDF5 refuses to truncate a file if any of its handles remain open.
				f, err := openFile(path)
				if err != nil {
					t.Fatal(err)
				}
				// Reserve the group name to make H5Gcreate2 fail during setup.
				group, err := f.CreateGroup(name)
				if err != nil {
					t.Fatal(err)
				}
				if err := group.Close(); err != nil {
					t.Fatal(err)
				}

				w := &Writer{File: f, Filename: path}
				err = w.initialize()
				var groupErr *ErrCreateGroup
				if !errors.As(err, &groupErr) || groupErr.GroupName != name {
					t.Fatalf("expected failure creating %s, got %v", name, err)
				}
				if f.ID() != 0 {
					t.Fatal("writer left the file open")
				}
				// Trigger is the last group. A failure at any group must leave
				// it unset and prevent all table creation.
				if w.TriggerGroup != nil || w.EventTable != nil {
					t.Fatalf("setup continued after failing to create %s", name)
				}
			}
		})
	}
}

func TestNewWriterTableFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "partial.h5")
	// An invalid deflate level fails setup after all groups have been created.
	setTestConfiguration(t, Configuration{CompressionLevel: 10})
	w, err := NewWriter(path)
	var tableErr *ErrCreateTable
	if w != nil || !errors.As(err, &tableErr) || tableErr.TableName != "events" {
		t.Fatalf("expected nil writer and events setup error, got %v, %v", w, err)
	}

	setTestConfiguration(t, Configuration{})
	w, err = NewWriter(path)
	if err != nil {
		t.Fatalf("retry after failed setup: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestNewWriterOpenFailureWithoutLogger(t *testing.T) {
	old := logger
	SetLogger(nil)
	t.Cleanup(func() { SetLogger(old) })
	setTestConfiguration(t, Configuration{})
	path := filepath.Join(t.TempDir(), "missing-directory", "out.h5")
	w, err := NewWriter(path)
	var openErr *ErrOpenFile
	if w != nil || !errors.As(err, &openErr) || openErr.Filename != path {
		t.Fatalf("expected nil writer and open error, got %v, %v", w, err)
	}
}
