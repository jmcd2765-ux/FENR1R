package moves

import "strings"

// Tags separates "<do ...>" orders from the words of a reply while it is still
// being written, so that they are never spoken or posted.
type Tags struct{ buf string }

const (
	open   = "<do"
	maxTag = 300
)

// Push adds a piece of the reply. It returns the words that are safe to say, and
// the orders that are complete.
func (t *Tags) Push(s string) (say string, orders []string) {
	t.buf += s
	var out strings.Builder
	for {
		i := strings.IndexByte(t.buf, '<')
		if i < 0 {
			out.WriteString(t.buf)
			t.buf = ""
			break
		}
		out.WriteString(t.buf[:i])
		t.buf = t.buf[i:]
		low := strings.ToLower(t.buf)
		if len(low) < len(open) && strings.HasPrefix(open, low) {
			break // it may still become a tag
		}
		if !strings.HasPrefix(low, open) || len(low) > 3 && !strings.ContainsRune(" :>=/", rune(low[3])) {
			if strings.HasPrefix(low, "</do>") { // a stray end
				t.buf = t.buf[5:]
				continue
			}
			if strings.HasPrefix("</do>", low) {
				break
			}
			out.WriteByte('<')
			t.buf = t.buf[1:]
			continue
		}
		end := strings.IndexByte(t.buf, '>')
		if end < 0 {
			if len(t.buf) > maxTag {
				t.buf = "" // never say half a tag
			}
			break
		}
		inside := strings.Trim(t.buf[3:end], " :=/\"")
		rest := t.buf[end+1:]
		if inside == "" { // written as <do>jump</do>
			j := strings.Index(strings.ToLower(rest), "</do>")
			if j < 0 {
				if len(rest) > maxTag {
					t.buf = ""
				}
				break
			}
			inside, rest = strings.TrimSpace(rest[:j]), rest[j+5:]
		}
		orders = append(orders, inside)
		t.buf = strings.TrimPrefix(rest, " ")
	}
	return out.String(), orders
}

// Flush returns words that were held back, once the reply is complete.
func (t *Tags) Flush() string {
	s := t.buf
	t.buf = ""
	if strings.HasPrefix(strings.ToLower(s), open) || strings.HasPrefix("</do>", strings.ToLower(s)) {
		return ""
	}
	return s
}
