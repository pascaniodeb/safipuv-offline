package engine

import (
	"testing"
)

func TestFormatVE(t *testing.T) {
	for _, c := range []struct {
		value string
		want  string
	}{
		{"0", "0,00"},
		{"1000", "1.000,00"},
		{"1234.5", "1.234,50"},
		{"1234567.891", "1.234.567,89"},
		{"-1234.5", "-1.234,50"},
		{"0.125", "0,13"}, // la mitad hacia afuera del cero, igual que Format2
		{"999999999999.99", "999.999.999.999,99"},
	} {
		if got := FormatVE(MustAmount(c.value)); got != c.want {
			t.Errorf("FormatVE(%s) = %q, debía ser %q", c.value, got, c.want)
		}
	}

	if got := FormatVE(nil); got != "0,00" {
		t.Errorf("FormatVE(nil) = %q, debía ser %q", got, "0,00")
	}
}
