package config

import "testing"

func TestResolve(t *testing.T) {
	for _, tt := range []struct {
		name, value string
		want        int
		wantErr     bool
	}{
		{name: "default", want: 8080},
		{name: "custom", value: "9000", want: 9000},
		{name: "upper bound", value: "65535", want: 65535},
		{name: "zero", value: "0", wantErr: true},
		{name: "negative", value: "-1", wantErr: true},
		{name: "out of range", value: "65536", wantErr: true},
		{name: "not a number", value: "http", wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("PORT", tt.value)
			cfg, err := Resolve()
			if tt.wantErr {
				if err == nil || cfg != nil {
					t.Fatalf("Resolve() = %v, %v; want nil config and an error", cfg, err)
				}
				return
			}
			if err != nil || cfg == nil || cfg.Port != tt.want {
				t.Fatalf("Resolve() = %+v, %v; want port %d and no error", cfg, err, tt.want)
			}
		})
	}
}
