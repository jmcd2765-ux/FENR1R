package moves

import (
	"strings"
	"testing"
)

func TestPresetsAreValid(t *testing.T) {
	for n, s := range map[string]string{"default": Default, "arrows": Arrows, "pad": Pad} {
		l, err := Parse(s)
		if err != nil {
			t.Errorf("%s: %v", n, err)
		}
		if l.NeedsPad() != (n == "pad") {
			t.Errorf("%s: needs the board: %v", n, l.NeedsPad())
		}
	}
}

func TestParseRefuses(t *testing.T) {
	for _, s := range []string{"", "jump", "jump = ", "jump = nokey", "x = win", "x = meta + r", "a = W\na = S", "x = Alt + Tab", "x = alt+f4", "x = Right Ctrl + Esc",
		"x = ctrl + alt + delete", "x = W 20s", "x = mouse move 1", "x = mouse move NaN 0", "x = stick up 0 0", "x = stick left 2 0", "<b> = W", "x = scroll", "x = W +"} {
		if _, err := Parse(s); err == nil {
			t.Errorf("%q was accepted", s)
		}
	}
	if _, err := Parse("turn = Left\nstrafe = rightshift + right\nswap = alt"); err != nil {
		t.Error(err)
	}
}

func TestOrders(t *testing.T) {
	l, _ := Parse(Default + "\nalt = alt\ntab = tab\nf5 = F5")
	for s, want := range map[string]string{
		"forward 2s":                 "forward 2000",
		"Forward for 1.5 seconds":    "forward 1500",
		"forward + jump 1s":          "forward + jump 1000",
		"look_left, attack":          "look left 300; attack 80",
		"wait 1s; jump":              "wait 1000; jump 80",
		"forward 999s":               "forward 10000",
		"alt + tab":                  "",
		"open cmd.exe":               "",
		"f5":                         "f5 80",
		"jump, press win+r, forward": "jump 80; forward 1000",
	} {
		st, _ := l.Order(s)
		var got []string
		for _, x := range st {
			got = append(got, x.String()+" "+trim(x.Ms))
		}
		if g := strings.Join(got, "; "); g != want {
			t.Errorf("%q: %q, want %q", s, g, want)
		}
	}
	long, _ := l.Order(strings.Repeat("forward 9s,", 30))
	if n := len(Trim(long)); n != 3 {
		t.Errorf("a long plan kept %d steps", n)
	}
}

func trim(f float64) string {
	s := []byte{}
	n := int(f)
	for ; n > 0; n /= 10 {
		s = append([]byte{byte('0' + n%10)}, s...)
	}
	return string(s)
}

func TestTagsInEverySplit(t *testing.T) {
	for in, want := range map[string][2]string{
		"<do forward 2s> On it, pup!":          {"On it, pup!", "forward 2s"},
		"Sure. <DO: jump><do attack>Take that": {"Sure. Take that", "jump|attack"},
		"<do>jump</do> hop":                    {"hop", "jump"},
		"I <3 you < me <dog> </b>":             {"I <3 you < me <dog> </b>", ""},
		"bye </do> now <do jum":                {"bye  now ", ""},
		"<do jump/>":                           {"", "jump"},
	} {
		for size := 1; size <= len(in); size++ {
			var g Tags
			say, orders := "", []string{}
			for i := 0; i < len(in); i += size {
				s, o := g.Push(in[i:min(len(in), i+size)])
				say += s
				orders = append(orders, o...)
			}
			say += g.Flush()
			if o := strings.Join(orders, "|"); strings.TrimSpace(say) != strings.TrimSpace(want[0]) || o != want[1] {
				t.Fatalf("%q in pieces of %d: %q and %q", in, size, say, o)
			}
		}
	}
}
