// Command genres writes rsrc_windows_amd64.syso: the application manifest,
// the icon and version information. Run it from the module root:
//
//	go run ./cmd/genres -version 0.1.0
package main

import (
	"flag"
	"image"
	"log"
	"os"

	"github.com/tc-hib/winres"
	"github.com/tc-hib/winres/version"

	"github.com/cyannuk/sing-box-win/icon"
)

func main() {
	ver := flag.String("version", "0.0.0", "file and product version")
	out := flag.String("o", "rsrc_windows_amd64.syso", "output file")
	flag.Parse()

	rs := &winres.ResourceSet{}
	rs.SetManifest(winres.AppManifest{
		Identity:            winres.AssemblyIdentity{Name: "sing-box-win"},
		Description:         "sing-box-win",
		ExecutionLevel:      winres.AsInvoker, // TUN elevates on demand
		DPIAwareness:        winres.DPIAware,  // windigo calls SetProcessDPIAware
		UseCommonControlsV6: true,
	})

	var images []image.Image
	for _, size := range []int{16, 20, 24, 32, 40, 48, 64, 256} {
		images = append(images, icon.Draw(icon.Running, size))
	}
	appIcon, err := winres.NewIconFromImages(images)
	if err != nil {
		log.Fatal(err)
	}
	if err := rs.SetIcon(winres.Name("APPICON"), appIcon); err != nil {
		log.Fatal(err)
	}

	vi := version.Info{}
	vi.SetFileVersion(*ver)
	vi.SetProductVersion(*ver)
	for key, value := range map[string]string{
		version.ProductName:      "sing-box-win",
		version.FileDescription:  "sing-box-win",
		version.OriginalFilename: "sing-box-win.exe",
		version.LegalCopyright:   "GPL-3.0-or-later",
	} {
		if err := vi.Set(0, key, value); err != nil {
			log.Fatal(err)
		}
	}
	rs.SetVersionInfo(vi)

	file, err := os.Create(*out)
	if err != nil {
		log.Fatal(err)
	}
	defer file.Close()
	if err := rs.WriteObject(file, winres.ArchAMD64); err != nil {
		log.Fatal(err)
	}
}
