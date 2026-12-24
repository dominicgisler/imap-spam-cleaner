package provider

import "testing"

func TestRspamdValidateConfigRequiresURL(t *testing.T) {
	tests := []struct {
		name    string
		config  map[string]string
		wantErr bool
	}{
		{"missing url", map[string]string{}, true},
		{"empty url", map[string]string{"url": ""}, true},
		{"valid url", map[string]string{"url": "http://localhost:11333"}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := (&Rspamd{}).ValidateConfig(tt.config)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ValidateConfig() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
