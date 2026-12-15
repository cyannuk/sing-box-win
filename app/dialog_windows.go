//go:build windows

package app

import (
	"github.com/rodrigocfd/windigo/co"
	"github.com/rodrigocfd/windigo/win"
	"github.com/rodrigocfd/windigo/x/cosh"
	"github.com/rodrigocfd/windigo/x/winsh"
)

// openFileDialog asks for a .conf/.json file to import.
func openFileDialog(owner win.HWND) (string, bool) {
	releaser := win.NewOleReleaser()
	defer releaser.Release()

	var dialog *winsh.IFileOpenDialog
	if err := win.CoCreateInstance(releaser, &cosh.CLSID_FileOpenDialog, nil,
		co.CLSCTX_INPROC_SERVER, &dialog); err != nil {
		return "", false
	}
	options, _ := dialog.GetOptions()
	_ = dialog.SetOptions(options | cosh.FOS_FORCEFILESYSTEM | cosh.FOS_FILEMUSTEXIST)
	_ = dialog.SetFileTypes([]winsh.COMDLG_FILTERSPEC{
		{Name: "WireGuard / AmneziaWG, sing-box JSON, ссылки", Spec: "*.conf;*.json;*.txt"},
		{Name: "Все файлы", Spec: "*.*"},
	})
	_ = dialog.SetFileTypeIndex(1)
	if ok, _ := dialog.Show(owner); !ok {
		return "", false
	}
	item, err := dialog.GetResult(releaser)
	if err != nil {
		return "", false
	}
	path, err := item.GetDisplayName(cosh.SIGDN_FILESYSPATH)
	return path, err == nil
}
