//go:build windows

package cua

import _ "embed"

//go:embed scripts/uia.ps1
var uiaScript string

//go:embed scripts/ocr.ps1
var ocrScript string

func scriptFor(name string) string {
	switch name {
	case "uia.ps1":
		return uiaScript
	case "ocr.ps1":
		return ocrScript
	}
	return ""
}
