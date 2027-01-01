package webui

import (
	"fmt"
	"net/http"
	"os"
)

// maxLogoBytes limits the size of a configured logo.
const maxLogoBytes = 512 << 10

// allowedLogoTypes are raster formats; SVG is excluded for configured logos
// because it can carry scripts. Built-in logos are part of the program and
// can be SVG.
var allowedLogoTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// LoadLogo reads the logo configured in product.logo_path; without one it
// returns nil.
func LoadLogo(logoPath string) ([]byte, error) {
	if logoPath == "" {
		return nil, nil
	}
	info, err := os.Stat(logoPath)
	if err != nil {
		return nil, fmt.Errorf("logo: %w", err)
	}
	if info.Size() > maxLogoBytes {
		return nil, fmt.Errorf("logo %s exceeds %d bytes", logoPath, maxLogoBytes)
	}
	logo, err := os.ReadFile(logoPath)
	if err != nil {
		return nil, fmt.Errorf("logo: %w", err)
	}
	if !allowedLogoTypes[http.DetectContentType(logo)] {
		return nil, fmt.Errorf("logo %s must be a PNG, JPEG, GIF or WebP image", logoPath)
	}
	return logo, nil
}
