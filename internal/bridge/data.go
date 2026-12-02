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
	if d := os.Getenv("IUNCTIO_DATA"); d != "" {
		return d
	}
	if runtime.GOOS == "windows" {
		if ad := os.Getenv("APPDATA"); ad != "" {
			return filepath.Join(ad, "Iunctio")
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".iunctio")
	}
	return "iunctio-data"
}
