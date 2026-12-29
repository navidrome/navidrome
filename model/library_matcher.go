package model

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// LibraryMatcher finds the library that contains an absolute path.
type LibraryMatcher struct {
	libraries    Libraries
	cleanedPaths []string
}

// NewLibraryMatcher sorts the libraries longest path first, so /music-classical is checked before /music.
func NewLibraryMatcher(libs Libraries) *LibraryMatcher {
	libs = slices.Clone(libs)
	slices.SortFunc(libs, func(i, j Library) int {
		return cmp.Compare(len(j.Path), len(i.Path))
	})
	cleanedPaths := make([]string, len(libs))
	for i, lib := range libs {
		cleanedPaths[i] = filepath.Clean(lib.Path)
	}
	return &LibraryMatcher{libraries: libs, cleanedPaths: cleanedPaths}
}

// FindLibrary returns the library whose path contains absolutePath.
func (lm *LibraryMatcher) FindLibrary(absolutePath string) (Library, bool) {
	for i, libPath := range lm.cleanedPaths {
		// A cleaned path only ends with a separator when it is a filesystem root
		if strings.HasPrefix(absolutePath, libPath) && (len(absolutePath) == len(libPath) ||
			absolutePath[len(libPath)] == filepath.Separator || strings.HasSuffix(libPath, string(filepath.Separator))) {
			return lm.libraries[i], true
		}
	}
	return Library{}, false
}

// LibraryRelativePath rebases an absolute path onto the library root, as the scanner's io/fs sees it
// (forward slashes). Relative paths, and absolute paths outside the library root, are returned unchanged.
func LibraryRelativePath(libPath, path string) string {
	if !filepath.IsAbs(path) {
		return path
	}
	// The library root may be relative (e.g. the default "./music"); it resolves against the same cwd
	absLib, err := filepath.Abs(libPath)
	if err != nil {
		return path
	}
	rel, err := filepath.Rel(absLib, path)
	if err != nil || !filepath.IsLocal(rel) {
		return path
	}
	return filepath.ToSlash(rel)
}

// ErrOutsideLibrary is also returned for a file that is not a regular file, such as a named pipe.
var ErrOutsideLibrary = errors.New("file resolves outside the library")

// ErrFileChanged means the path was replaced after the file was opened, so a later attempt may succeed.
var ErrFileChanged = errors.New("file changed while it was checked")

// OpenInLibrary opens path, without blocking on a named pipe, and returns it only if CheckInLibrary accepts it.
func OpenInLibrary(libPath, path string) (*os.File, string, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, "", err
	}
	target, err := CheckInLibrary(libPath, path, f)
	if err != nil {
		f.Close()
		return nil, "", err
	}
	return f, target, nil
}

// CheckInLibrary returns the file path resolves to, if f (opened from path) is that file and it is inside
// libPath or inside path's own folder, which may be a linked folder outside the library.
func CheckInLibrary(libPath, path string, f fs.File) (string, error) {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if target, err = filepath.Abs(target); err != nil {
		return "", err
	}
	// Checked against the open file, so a link swapped after the open is caught.
	openInfo, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !openInfo.Mode().IsRegular() {
		return "", ErrOutsideLibrary
	}
	// Lstat, so a link put back at target after it was resolved does not pass as target.
	targetInfo, err := os.Lstat(target)
	if err != nil {
		return "", err
	}
	if !os.SameFile(openInfo, targetInfo) {
		return "", ErrFileChanged
	}
	var rootErr error
	for _, dir := range []string{libPath, filepath.Dir(path)} {
		if dir == "" {
			continue
		}
		root, err := filepath.EvalSymlinks(dir)
		if err == nil {
			root, err = filepath.Abs(root)
		}
		if err != nil {
			rootErr = err
			continue
		}
		if rel, err := filepath.Rel(root, target); err == nil && filepath.IsLocal(rel) {
			return target, nil
		}
	}
	if rootErr != nil {
		return "", rootErr
	}
	return "", ErrOutsideLibrary
}
