package mailhtml

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"image"
	"io"
	"strconv"
	"strings"
)

const (
	svgMIME   = "image/svg+xml"
	svgPolicy = "sandbox; default-src 'none'; img-src data:; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
)

// Keep SVG in an image context. Validate the XML before returning the original
// root bytes, omitting the prolog and unsupported layers. The Go
// XML decoder never fetches DTDs. Do not insert this markup into the mail DOM.
func svgImage(data []byte) []byte {
	if len(data) > 1<<20 {
		return nil
	}
	data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}))
	if len(data) == 0 || data[0] != '<' {
		return nil
	}
	d := xml.NewDecoder(bytes.NewReader(data))
	var start, end int64
	var cleaned []byte
	skipDepth := 0
	depth, count := 0, 0
	remainingPixels := 16 << 20
	for {
		offset := d.InputOffset()
		token, err := d.Token()
		if err == io.EOF && end > start {
			// Copy even an unmodified root. A tiny slice can otherwise retain
			// the entire response, including a large discarded prolog.
			return append(cleaned, data[start:end]...)
		}
		if err != nil {
			return nil
		}
		switch t := token.(type) {
		case xml.StartElement:
			depth++
			count++
			if end != 0 || depth > 64 || count > 10000 {
				return nil
			}
			if depth == 1 {
				if t.Name.Local != "svg" || t.Name.Space != "http://www.w3.org/2000/svg" {
					return nil
				}
				start = offset
			}
			// Skip whole elements by byte offsets to preserve namespace prefixes,
			// CSS and path data. Still parse every token for complexity limits.
			if skipDepth != 0 {
				continue
			}
			drop := false
			switch strings.ToLower(t.Name.Local) {
			case "script", "foreignobject", "iframe", "object", "embed":
				return nil
			case "animate", "animatetransform", "animatemotion", "animatecolor", "set", "discard":
				drop = true
			}
			for _, a := range t.Attr {
				name := strings.ToLower(a.Name.Local)
				if strings.HasPrefix(name, "on") || name == "base" || name == "src" {
					return nil
				}
				if name == "href" && !drop {
					ref := strings.TrimSpace(a.Value)
					if strings.HasPrefix(ref, "#") {
						continue
					}
					switch t.Name.Local {
					case "image", "feImage":
						pixels := embeddedRasterPixels(ref)
						if pixels == 0 || pixels > remainingPixels {
							drop = true
						} else {
							remainingPixels -= pixels
						}
					case "use":
						drop = true
					default:
						return nil
					}
				}
				if depth == 1 && (name == "width" || name == "height") && !svgDimension(a.Value) {
					return nil
				}
			}
			if drop {
				cleaned = append(cleaned, data[start:offset]...)
				skipDepth = depth
			}
		case xml.EndElement:
			if skipDepth == depth {
				start = d.InputOffset()
				skipDepth = 0
			}
			depth--
			if depth == 0 {
				end = d.InputOffset()
			}
		case xml.CharData:
			if depth == 0 && len(bytes.TrimSpace(t)) != 0 {
				return nil
			}
		case xml.Directive:
			if count != 0 || !bytes.HasPrefix(t, []byte("DOCTYPE svg")) || bytes.ContainsRune(t, '[') {
				return nil
			}
		case xml.ProcInst:
			if count != 0 || t.Target != "xml" {
				return nil
			}
		}
	}
}

func svgDimension(value string) bool {
	value = strings.TrimSpace(value)
	if value == "auto" {
		return true
	}
	// Convert common print/export units to CSS pixels.
	scale := 1.0
	for unit, factor := range map[string]float64{"px": 1, "%": 1, "pt": 96.0 / 72, "pc": 16, "in": 96, "cm": 96 / 2.54, "mm": 96 / 25.4} {
		if strings.HasSuffix(value, unit) {
			value = strings.TrimSuffix(value, unit)
			scale = factor
			break
		}
	}
	n, err := strconv.ParseFloat(value, 64)
	return err == nil && n > 0 && n*scale <= 8192
}

// Vector editors often put base64 bitmaps in <defs> and reference them with
// <use>. Allow only self-contained raster data on image layers, never nested SVG.
func embeddedRasterPixels(ref string) int {
	header, payload, ok := strings.Cut(ref, ",")
	if !ok {
		return 0
	}
	header = strings.ToLower(header)
	switch header {
	case "data:image/png;base64", "data:image/jpeg;base64", "data:image/gif;base64", "data:image/webp;base64":
	default:
		return 0
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return 0
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || !validImage(cfg, kind) || header != "data:image/"+kind+";base64" {
		return 0
	}
	return cfg.Width * cfg.Height
}
