package labels

import (
	"slices"
	"testing"
)

func TestParse(t *testing.T) {
	for _, ok := range []string{"env=prod", "gpu", "backup=täglich", "team.name=shop_1", "a-b"} {
		if _, err := Parse(ok); err != nil {
			t.Errorf("Parse(%q): %v", ok, err)
		}
	}
	for _, bad := range []string{"", "env=", "=prod", "a b", "x=y=z", "semi;colon", "a/b"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("Parse(%q) accepted", bad)
		}
	}
}

func TestNormalize(t *testing.T) {
	got, err := Normalize([]string{" env=prod ", "ssd", "SSD", "team=shop"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"env=prod", "ssd", "team=shop"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if _, err := Normalize([]string{"env=prod", "env=lab"}); err == nil {
		t.Fatal("duplicate key accepted")
	}
	many := make([]string, MaxPerHost+1)
	for i := range many {
		many[i] = "t" + string(rune('a'+i))
	}
	if _, err := Normalize(many); err == nil {
		t.Fatal("too many labels accepted")
	}
}

func TestSelector(t *testing.T) {
	host := []string{"env=prod", "team=shop", "ssd"}
	cases := []struct {
		terms []string
		want  bool
	}{
		{nil, true},
		{[]string{"env=prod"}, true},
		{[]string{"ENV=Prod"}, true},
		{[]string{"env"}, true},
		{[]string{"ssd"}, true},
		{[]string{"env=prod", "team=shop"}, true},
		{[]string{"env=lab"}, false},
		{[]string{"env=prod", "gpu"}, false},
		{[]string{"ssd=yes"}, false},
	}
	for _, c := range cases {
		s, err := ParseSelector(c.terms)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.Matches(host); got != c.want {
			t.Errorf("%v.Matches = %v, want %v", c.terms, got, c.want)
		}
	}
	a, _ := ParseSelector([]string{"env=prod", "team=shop"})
	b, _ := ParseSelector([]string{"env=prod"})
	c, _ := ParseSelector([]string{"env"})
	if a.Specificity() <= b.Specificity() || b.Specificity() <= c.Specificity() {
		t.Fatal("specificity order wrong")
	}
	if _, err := MustSelector([]string{" "}); err == nil {
		t.Fatal("empty selector accepted")
	}
}
