package trace

import "strings"

// maskSQL replaces the values written into a query with "?", folds white
// space and shortens lists of values, so that stored queries carry no
// personal data and equal queries look equal. Placeholders ($1, :name, @p0)
// and quoted identifiers stay. MySQL also quotes text with double quotes,
// which doubleQuoted says.
func maskSQL(q string, doubleQuoted bool) string {
	var b strings.Builder
	b.Grow(min(len(q), maxStatementLen))
	n := len(q)
	space := false
	// word reports whether the last written byte belongs to an identifier.
	word := false
	write := func(s string, isWord bool) {
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteString(s)
		word = isWord
	}
	for i := 0; i < n; {
		switch ch := q[i]; {
		case ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r':
			space, word = true, false
			i++
		case ch == '-' && i+1 < n && q[i+1] == '-':
			for i < n && q[i] != '\n' {
				i++
			}
			space, word = true, false
		case ch == '/' && i+1 < n && q[i+1] == '*':
			end := strings.Index(q[i+2:], "*/")
			if end < 0 {
				i = n
			} else {
				i += end + 4
			}
			space, word = true, false
		case ch == '\'':
			i = skipQuoted(q, i, '\'')
			write("?", false)
		case ch == '"' || ch == '`':
			end := skipQuoted(q, i, ch)
			name := q[i:end]
			// One that never ends or holds a quote may hide text.
			if (doubleQuoted && ch == '"') || strings.Contains(name, "'") || len(name) < 2 || name[len(name)-1] != ch {
				name = "?"
			}
			write(name, false)
			i = end
		case ch == '$' && !word:
			end := i + 1
			for end < n && isWordByte(q[end]) {
				end++
			}
			// $tag$ … $tag$ quotes text; $1 is a placeholder.
			if end < n && q[end] == '$' && (end == i+1 || q[i+1] < '0' || q[i+1] > '9') {
				tag := q[i : end+1]
				rest := strings.Index(q[end+1:], tag)
				if rest < 0 {
					i = n
				} else {
					i = end + 1 + rest + len(tag)
				}
				write("?", false)
				continue
			}
			write(q[i:end], true)
			i = end
		case ch >= '0' && ch <= '9' && !word:
			end := i + 1
			for end < n && (isWordByte(q[end]) || q[end] == '.') {
				end++
			}
			write("?", false)
			i = end
		case isWordByte(ch) || ch == ':' || ch == '@' || ch == '#':
			end := i + 1
			for end < n && isWordByte(q[end]) {
				end++
			}
			write(q[i:end], true)
			i = end
		default:
			write(string(ch), false)
			i++
		}
	}
	return foldLists(b.String())
}

// skipQuoted returns the index after the quoted text starting at i. A
// doubled quote and, in text, a backslash keep it open.
func skipQuoted(q string, i int, quote byte) int {
	for i++; i < len(q); i++ {
		switch {
		case q[i] == '\\' && quote == '\'' && i+1 < len(q):
			i++
		case q[i] == quote && i+1 < len(q) && q[i+1] == quote:
			i++
		case q[i] == quote:
			return i + 1
		}
	}
	return len(q)
}

func isWordByte(c byte) bool {
	return c == '_' || c >= 0x80 || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// foldLists shortens "(?, ?, ?)" to "(?)" and repeated groups of a
// multi-row insert to one.
func foldLists(q string) string {
	for _, r := range []string{"?, ?", "?,?", "? , ?"} {
		for strings.Contains(q, r) {
			q = strings.ReplaceAll(q, r, "?")
		}
	}
	for _, r := range []string{"(?), (?)", "(?),(?)"} {
		for strings.Contains(q, r) {
			q = strings.ReplaceAll(q, r, "(?)")
		}
	}
	return q
}
