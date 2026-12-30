package mailhtml

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"
)

// The parser handles declaration boundaries and comments. Its Values are
// normalized, so use the lexer on the original spans for lossless edits.
type mailStyle struct {
	properties map[string]cssProperty
	images     []cssImage
}

type cssProperty struct {
	value     string
	important bool
}

type cssImage struct {
	start, end int
	url        string
}

// The parser buffers one grammar at a time. Bound the number of tokens
// before handing it a large, potentially punctuation-heavy style block.
const maxStyleTokens = 64 << 10
const maxStyleDepth = 64

func withinStyleBudget(input *parse.Input) bool {
	lex := css.NewLexer(input)
	for i := 0; i <= maxStyleTokens; i++ {
		if kind, _ := lex.Next(); kind == css.ErrorToken {
			return true
		}
	}
	return false
}

func parseStyle(raw string, inline bool) mailStyle {
	var style mailStyle
	if len(raw) > maxDocument || !inline && !strings.Contains(raw, "(") {
		return style
	}
	input := parse.NewInputString(raw)
	defer input.Restore()
	if len(raw) > maxStyleTokens {
		if !withinStyleBudget(input) {
			return style
		}
		input.Reset()
	}
	p := css.NewParser(input, inline)
	depth := 0
	for {
		start := p.Offset()
		kind, _, name := p.Next()
		switch kind {
		case css.ErrorGrammar:
			if !p.HasParseError() || p.Offset() <= start {
				return style
			}
		case css.BeginAtRuleGrammar, css.BeginRulesetGrammar:
			depth++
			if depth > maxStyleDepth {
				return style
			}
		case css.EndAtRuleGrammar, css.EndRulesetGrammar:
			depth--
		case css.DeclarationGrammar, css.CustomPropertyGrammar:
			if inline && depth != 0 {
				continue
			}
			key := strings.ToLower(cssUnescape(string(name)))
			switch key {
			case "width", "height", "opacity", "display", "visibility":
				if inline {
					style.record(key, p.Values())
				}
			case "background", "background-image", "border-image", "border-image-source",
				"list-style", "list-style-image", "content", "mask", "mask-image",
				"-webkit-mask", "-webkit-mask-image", "cursor", "shape-outside":
				style.scanImages(raw[start:p.Offset()], start)
			default:
				if kind == css.CustomPropertyGrammar {
					style.scanImages(raw[start:p.Offset()], start)
				}
			}
		}
	}
}

// Only simple, explicit values are evidence. A later dynamic value such as
// var(--size) makes the dimension unknown even when HTML has a width hint.
func (s *mailStyle) record(key string, tokens []css.Token) {
	var prop cssProperty
	n := len(tokens)
	if n >= 3 && string(tokens[n-2].Data) == "!" && tokens[n-1].TokenType == css.IdentToken &&
		strings.EqualFold(cssUnescape(string(tokens[n-1].Data)), "important") {
		prop.important = true
		tokens = tokens[:n-2]
	}
	if len(tokens) == 0 || s.properties[key].important && !prop.important {
		return
	}
	if len(tokens) == 1 {
		switch tokens[0].TokenType {
		case css.IdentToken, css.DimensionToken, css.NumberToken, css.PercentageToken:
			prop.value = strings.ToLower(cssUnescape(string(tokens[0].Data)))
		default:
			return
		}
	}
	if s.properties == nil {
		s.properties = make(map[string]cssProperty)
	}
	s.properties[key] = prop
}

// Only a string at the beginning of an image-set option is a URL.
// Strings inside type(), content, comments or selectors stay untouched.
func (s *mailStyle) scanImages(decl string, offset int) {
	if !strings.Contains(decl, "(") {
		return
	}
	input := parse.NewInputString(decl)
	defer input.Restore()
	lex := css.NewLexer(input)
	var sets [maxStyleDepth + 1]bool
	depth, urlStart := 0, -1
	candidate := false
	first := len(s.images)
	for {
		start := input.Offset()
		kind, data := lex.Next()
		end := input.Offset()
		if kind == css.ErrorToken {
			if depth != 0 {
				s.images = s.images[:first]
			}
			return
		}
		if kind == css.WhitespaceToken || kind == css.CommentToken {
			continue
		}
		var value string
		switch kind {
		case css.FunctionToken, css.LeftParenthesisToken:
			depth++
			if depth >= len(sets) || urlStart >= 0 {
				s.images = s.images[:first]
				return
			}
			name := strings.ToLower(cssUnescape(string(data[:len(data)-1])))
			sets[depth] = name == "image-set" || name == "-webkit-image-set"
			candidate = sets[depth]
			// A hex-escaped function name can be a FunctionToken even for url().
			if name == "url" {
				urlStart = start
			}
			continue
		case css.RightParenthesisToken:
			if depth == 0 {
				return
			}
			depth--
			if urlStart >= 0 {
				start, urlStart = urlStart, -1
				_, value, _ = strings.Cut(decl[start:end-1], "(")
				// Validate the argument with the same URL grammar as plain url().
				arg := parse.NewInputString("url(" + value + ")")
				token, data := css.NewLexer(arg).Next()
				arg.Restore()
				if token != css.URLToken || len(data) != len(value)+5 {
					value = ""
				}
			}
		case css.CommaToken:
			candidate = sets[depth]
			continue
		case css.URLToken:
			if data[len(data)-1] == ')' {
				_, value, _ = strings.Cut(string(data[:len(data)-1]), "(")
			}
		case css.StringToken:
			if candidate {
				value = string(data)
			}
		}
		candidate = false
		if value == "" {
			continue
		}
		value = strings.Trim(value, " \n\r\t\f")
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		value = cssUnescape(value)
		if len(value) >= 4 && strings.EqualFold(value[:4], "cid:") {
			s.images = append(s.images, cssImage{offset + start, offset + end, value})
		} else if u, ok := WebURL(value); ok {
			s.images = append(s.images, cssImage{offset + start, offset + end, u})
		}
	}
}

// Decode CSS escapes only inside recognized tokens. Never emit decoded sender
// text into a style element, where it could change HTML or CSS boundaries.
func cssUnescape(raw string) string {
	if !strings.Contains(raw, `\`) {
		return raw
	}
	var b strings.Builder
	for {
		before, rest, ok := strings.Cut(raw, `\`)
		b.WriteString(before)
		if !ok {
			return b.String()
		}
		if rest == "" {
			return ""
		}
		n := 0
		for n < len(rest) && n < 6 && strings.IndexByte("0123456789abcdefABCDEF", rest[n]) >= 0 {
			n++
		}
		if n != 0 {
			code, _ := strconv.ParseUint(rest[:n], 16, 32)
			if code == 0 || !utf8.ValidRune(rune(code)) {
				return ""
			}
			b.WriteRune(rune(code))
			raw = rest[n:]
			if raw == "" || strings.IndexByte(" \t\r\n\f", raw[0]) < 0 {
				continue
			}
		} else {
			raw = rest
			if strings.IndexByte("\r\n\f", raw[0]) < 0 {
				b.WriteByte(raw[0])
			}
		}
		if strings.HasPrefix(raw, "\r\n") {
			raw = raw[2:]
		} else {
			raw = raw[1:]
		}
	}
}

func (s mailStyle) rewrite(raw string, doc *Document, resources *resourceList, cid func(string) string, allow, pixel bool) string {
	var out strings.Builder
	pos := 0
	for _, img := range s.images {
		var local string
		if strings.EqualFold(img.url[:4], "cid:") {
			local = cid(img.url[4:])
		} else {
			doc.Remote = true
			if !allow {
				continue
			}
			local = resources.register(img.url, pixel)
		}
		out.WriteString(raw[pos:img.start])
		if local == "" {
			out.WriteString("none")
		} else {
			out.WriteString(`url("`)
			out.WriteString(local)
			out.WriteString(`")`)
		}
		pos = img.end
	}
	if pos == 0 {
		return raw
	}
	out.WriteString(raw[pos:])
	return out.String()
}
