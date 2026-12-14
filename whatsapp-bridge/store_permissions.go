package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

func restrictPermissions(path string, mode fs.FileMode) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Mode().Perm() & ^mode == 0 {
		return nil
	}
	return os.Chmod(path, info.Mode().Perm()&mode)
}

func privateDirectory(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	return restrictPermissions(path, 0700)
}

func prepareStore() error {
	if root := os.Getenv("WHATSAPP_STORE_DIR"); root != "" && !filepath.IsAbs(root) {
		return errors.New("WHATSAPP_STORE_DIR must be an absolute path")
	}
	if err := privateDirectory(storePath()); err != nil {
		return err
	}
	return filepath.WalkDir(storePath(), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return restrictPermissions(path, 0700)
		}
		if entry.Type().IsRegular() {
			return restrictPermissions(path, 0600)
		}
		return nil
	})
}

func privateFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := restrictPermissions(path, 0600); err != nil {
		return err
	}
	if err := f.Truncate(0); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Close()
}

func prepareDatabase(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return restrictPermissions(path, 0600)
}

// updatePairingQR keeps the pairing QR in memory for the /status panel (nil once paired). It also
// removes the store/whatsapp-qr.png an older bridge left behind, so no pairing QR stays on disk.
func updatePairingQR(png []byte) error {
	qrState.Lock()
	qrState.png = png
	qrState.Unlock()
	err := os.Remove(storePath("whatsapp-qr.png"))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
