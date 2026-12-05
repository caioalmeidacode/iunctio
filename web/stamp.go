package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"regexp"
	"time"
)

var iconLink = regexp.MustCompile(`href="(img/[^"?]+)"`)

type stampedFS struct{ fs.FS }

type stampedFile struct {
	*bytes.Reader
	info fs.FileInfo
}

func (f stampedFile) Stat() (fs.FileInfo, error) { return f.info, nil }
func (f stampedFile) Close() error               { return nil }

type stampedInfo struct {
	fs.FileInfo
	size int64
}

func (i stampedInfo) Size() int64        { return i.size }
func (i stampedInfo) ModTime() time.Time { return time.Time{} }

func (s stampedFS) Open(name string) (fs.File, error) {
	f, err := s.FS.Open(name)
	if err != nil || name != "index.html" {
		return f, err
	}
	info, err := f.Stat()
	f.Close()
	if err != nil {
		return nil, err
	}
	page, err := fs.ReadFile(s.FS, name)
	if err != nil {
		return nil, err
	}
	page = iconLink.ReplaceAllFunc(page, func(m []byte) []byte {
		path := string(iconLink.FindSubmatch(m)[1])
		data, err := fs.ReadFile(s.FS, path)
		if err != nil {
			return m
		}
		sum := sha256.Sum256(data)
		return []byte(`href="` + path + `?h=` + hex.EncodeToString(sum[:6]) + `"`)
	})
	return stampedFile{bytes.NewReader(page), stampedInfo{info, int64(len(page))}}, nil
}
