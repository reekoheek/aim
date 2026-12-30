package config

import (
	"maps"
	"slices"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestOneOrMany(t *testing.T) {
	tests := []struct {
		text    string
		want    []string
		wantErr string
	}{
		{text: "a", want: []string{"a"}},
		{text: "[a, b]", want: []string{"a", "b"}},
		{text: "[]", want: []string{}},
		{text: "[a, null]", wantErr: `line 1: list item is empty, quote it if "null" is meant literally`},
		{text: "{a: b}", wantErr: `line 1: list item must be plain text`},
	}

	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			var got oneOrMany
			checkDecoded(t, yaml.Unmarshal([]byte(tt.text), &got), tt.wantErr)
			if tt.wantErr == "" && !slices.Equal(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTextList(t *testing.T) {
	tests := []struct {
		name    string
		text    string
		want    []string
		wantErr string
	}{
		{name: "values keep their spelling", text: `[-ngl, 999, --temp, 1.0, -fa, on, true, "${PORT}", ~/x]`, want: []string{"-ngl", "999", "--temp", "1.0", "-fa", "on", "true", "${PORT}", "~/x"}},
		{name: "quoted empty text", text: `[""]`, want: []string{""}},
		{name: "map item", text: "[--host, {host}]", wantErr: `line 1: list item must be plain text`},
		{name: "empty map", text: "[{}]", wantErr: "line 1: list item must be plain text"},
		{name: "nested list", text: "[[a]]", wantErr: "line 1: list item must be plain text"},
		{name: "empty item", text: "- a\n-\n", wantErr: `line 2: list item is empty, quote it if "" is meant literally`},
		{name: "tilde", text: "[~]", wantErr: `line 1: list item is empty, quote it if "~" is meant literally`},
		{name: "single value", text: "-ngl 999", wantErr: "line 1: value must be a list such as [a, b]"},
		{name: "map", text: "{-ngl: 999}", wantErr: "line 1: value must be a list such as [a, b]"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got textList
			checkDecoded(t, yaml.Unmarshal([]byte(tt.text), &got), tt.wantErr)
			if tt.wantErr == "" && !slices.Equal(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTextListFollowsAliases(t *testing.T) {
	var got struct {
		First  textList
		Second textList
	}
	checkDecoded(t, yaml.Unmarshal([]byte("first: [&budget 1500]\nsecond: [*budget]"), &got), "")
	if want := []string{"1500"}; !slices.Equal(got.Second, want) {
		t.Errorf("got %q, want %q", got.Second, want)
	}
}

func TestDuration(t *testing.T) {
	tests := []struct {
		text    string
		want    time.Duration
		wantErr string
	}{
		{text: "0", want: 0},
		{text: "1h", want: time.Hour},
		{text: "1h30m", want: 90 * time.Minute},
		{text: "3600", wantErr: `line 1: "3600" is not a duration, use a unit such as 1h or 30m`},
		{text: "soon", wantErr: `line 1: "soon" is not a duration, use a unit such as 1h or 30m`},
	}

	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			var got duration
			checkDecoded(t, yaml.Unmarshal([]byte(tt.text), &got), tt.wantErr)
			if time.Duration(got) != tt.want {
				t.Errorf("got %v, want %v", time.Duration(got), tt.want)
			}
		})
	}
}

func checkDecoded(t *testing.T, err error, want string) {
	t.Helper()
	got := ""
	if err != nil {
		got = err.Error()
	}
	if got != want {
		t.Fatalf("error %q, want %q", got, want)
	}
}

func TestTextMap(t *testing.T) {
	const notMap = `value must be a map with unique names such as NAME: "value"`
	tests := []struct {
		name    string
		text    string
		want    textMap
		wantErr string
	}{
		{name: "scalars", text: `{A: 1, B: on, C: ""}`, want: textMap{"A": "1", "B": "on", "C": ""}},
		{name: "alias", text: `{A: &x y, B: *x}`, want: textMap{"A": "y", "B": "y"}},
		{name: "list", text: "[A=1]", wantErr: "line 1: " + notMap},
		{name: "duplicate", text: "{A: 1, A: 2}", wantErr: "line 1: " + notMap},
		{name: "empty value", text: "{A: }", wantErr: `line 1: value of A must be plain text, use "" for an empty one`},
		{name: "nested", text: "{A: [b]}", wantErr: `line 1: value of A must be plain text, use "" for an empty one`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got textMap
			checkDecoded(t, yaml.Unmarshal([]byte(tt.text), &got), tt.wantErr)
			if tt.wantErr == "" && !maps.Equal(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
