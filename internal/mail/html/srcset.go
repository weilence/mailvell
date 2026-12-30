package mailhtml

import (
	"regexp"
	"strconv"
	"strings"
)

// HTML's srcset algorithm separates URLs on ASCII whitespace. Commas
// within URLs (especially data:) and parentheses do not start candidates.
const asciiSpace = " \t\n\r\f"

var densityNumber = regexp.MustCompile(`^-?([0-9]+(\.[0-9]+)?|\.[0-9]+)([eE][+-]?[0-9]+)?$`)

func validDescriptors(fields []string) bool {
	var w, h, x bool
	for _, field := range fields {
		if len(field) < 2 {
			return false
		}
		n := field[:len(field)-1]
		switch field[len(field)-1] {
		case 'w', 'h':
			if x || strings.Trim(n, "0123456789") != "" || strings.Trim(n, "0") == "" {
				return false
			}
			if strings.HasSuffix(field, "w") {
				if w {
					return false
				}
				w = true
			} else {
				if h {
					return false
				}
				h = true
			}
		case 'x':
			if x || w || h || !densityNumber.MatchString(n) {
				return false
			}
			f, err := strconv.ParseFloat(n, 64)
			if err != nil || f < 0 {
				return false
			}
			x = true
		default:
			return false
		}
	}
	return !h || w
}

func (l *resourceList) candidates(raw string, pixel, allow bool, cid func(string) string) (string, bool) {
	var out []string
	remote := false
	for {
		raw = strings.TrimLeft(raw, asciiSpace+",")
		if raw == "" {
			break
		}
		end := strings.IndexAny(raw, asciiSpace)
		if end < 0 {
			end = len(raw)
		}
		token := raw[:end]
		raw = raw[end:]
		var descriptors []string
		if strings.HasSuffix(token, ",") {
			token = strings.TrimRight(token, ",")
		} else {
			paren := false
			i := 0
			for ; i < len(raw); i++ {
				if raw[i] == ',' && !paren {
					break
				}
				if raw[i] == '(' {
					paren = true
				} else if raw[i] == ')' {
					paren = false
				}
			}
			descriptors = strings.FieldsFunc(raw[:i], func(r rune) bool { return strings.ContainsRune(asciiSpace, r) })
			raw = raw[i:]
			if !validDescriptors(descriptors) {
				continue
			}
		}
		lower := strings.ToLower(token)
		switch {
		case strings.HasPrefix(lower, "data:image/"):
		case strings.HasPrefix(lower, "cid:"):
			token = cid(token[4:])
		default:
			u, ok := WebURL(token)
			if !ok {
				continue
			}
			remote = true
			if allow {
				token = l.register(u, pixel)
			}
		}
		if token != "" {
			out = append(out, strings.Join(append([]string{token}, descriptors...), " "))
		}
	}
	return strings.Join(out, ", "), remote
}
