package config

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestParseTolerantBool(t *testing.T) {
	cases := []struct {
		in   string
		want bool
		ok   bool
	}{
		{"true", true, true},
		{"TRUE", true, true},
		{"t", true, true},
		{"yes", true, true},
		{"YES", true, true},
		{"Y", true, true},
		{"1", true, true},
		{"on", true, true},
		{"On", true, true},
		{"false", false, true},
		{"f", false, true},
		{"no", false, true},
		{"n", false, true},
		{"0", false, true},
		{"off", false, true},
		{"", false, true}, // пустая строка — как blank в ruby
		{"  true  ", true, true},
		{"maybe", false, false},
		{"2", false, false},
		{"истина", false, false},
	}
	for _, tc := range cases {
		got, err := ParseTolerantBool(tc.in)
		if tc.ok && err != nil {
			t.Errorf("ParseTolerantBool(%q): неожиданная ошибка: %v", tc.in, err)
			continue
		}
		if !tc.ok && err == nil {
			t.Errorf("ParseTolerantBool(%q): ожидалась ошибка, получено %v", tc.in, got)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseTolerantBool(%q) = %v, ожидалось %v", tc.in, got, tc.want)
		}
	}
}

func TestTolerantBoolUnmarshalYAML(t *testing.T) {
	cases := []struct {
		yaml string
		want TolerantBool
	}{
		{`twoway: true`, true},
		{`twoway: false`, false},
		{`twoway: True`, true},
		{`twoway: "true"`, true},
		{`twoway: "yes"`, true},
		{`twoway: "YES"`, true},
		{`twoway: "y"`, true},
		{`twoway: "1"`, true},
		{`twoway: "on"`, true},
		{`twoway: "t"`, true},
		{`twoway: "no"`, false},
		{`twoway: "off"`, false},
		{`twoway: "0"`, false},
		{`twoway: 1`, true},
		{`twoway: 0`, false},
		{`twoway:`, false}, // null → false, как nil в ruby
	}
	for _, tc := range cases {
		var s struct {
			TwoWay TolerantBool `yaml:"twoway"`
		}
		if err := yaml.Unmarshal([]byte(tc.yaml), &s); err != nil {
			t.Errorf("yaml.Unmarshal(%q): неожиданная ошибка: %v", tc.yaml, err)
			continue
		}
		if s.TwoWay != tc.want {
			t.Errorf("yaml.Unmarshal(%q): TwoWay = %v, ожидалось %v", tc.yaml, s.TwoWay, tc.want)
		}
	}

	bad := []string{
		`twoway: maybe`,
		`twoway: 2`,
		`twoway: [true]`,
		`twoway: {a: 1}`,
	}
	for _, y := range bad {
		var s struct {
			TwoWay TolerantBool `yaml:"twoway"`
		}
		if err := yaml.Unmarshal([]byte(y), &s); err == nil {
			t.Errorf("yaml.Unmarshal(%q): ожидалась ошибка, разбор прошёл успешно", y)
		}
	}
}

// TestTolerantBoolErrorMessage — ошибка обязана называть значение и допустимые формы.
func TestTolerantBoolErrorMessage(t *testing.T) {
	var s struct {
		TwoWay TolerantBool `yaml:"twoway"`
	}
	err := yaml.Unmarshal([]byte("twoway: maybe"), &s)
	if err == nil {
		t.Fatal("ожидалась ошибка")
	}
	for _, want := range []string{"maybe", "true/yes/y/1/on/t"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("ошибка %q не содержит %q", err.Error(), want)
		}
	}
}
