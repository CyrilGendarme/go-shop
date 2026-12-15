// Package jsonfile keeps one value in a JSON file, written atomically.
package jsonfile

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// File guards one JSON document. The zero value with Path set is ready to use.
type File[T any] struct {
	Path string
	mu   sync.Mutex
}

// New returns a File at path.
func New[T any](path string) *File[T] { return &File[T]{Path: path} }

func (f *File[T]) load() (T, error) {
	var v T
	b, err := os.ReadFile(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	err = json.Unmarshal(b, &v)
	return v, err
}

func (f *File[T]) save(v T) error {
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := f.Path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.Path)
}

// Read returns the current value (the zero value if the file does not exist).
func (f *File[T]) Read() (T, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.load()
}

// Update loads the value, lets fn change it and saves it, under one lock.
func (f *File[T]) Update(fn func(*T) error) (T, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, err := f.load()
	if err != nil {
		return v, err
	}
	if err := fn(&v); err != nil {
		return v, err
	}
	return v, f.save(v)
}
