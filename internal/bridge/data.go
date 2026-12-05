package bridge

import (
	"os"
	"path/filepath"
	"runtime"
)

type Session struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
}

func DataRoot() string {
	if d := os.Getenv("NEMESIS_DATA"); d != "" {
		return d
	}
	if runtime.GOOS == "windows" {
		if ad := os.Getenv("APPDATA"); ad != "" {
			return filepath.Join(ad, "Nemesis")
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".nemesis")
	}
	return "nemesis-data"
}

func AdoptLegacyData(root string) {
	if _, err := os.Stat(root); err == nil {
		return
	}
	old := filepath.Join(filepath.Dir(root), "Iunctio")
	if runtime.GOOS != "windows" {
		old = filepath.Join(filepath.Dir(root), ".iunctio")
	}
	if st, err := os.Stat(old); err == nil && st.IsDir() {
		os.Rename(old, root)
	}
}
