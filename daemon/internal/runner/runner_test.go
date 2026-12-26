package runner

import "testing"

func TestValidateMemoryArg(t *testing.T) {
	valid := []string{"512m", "2g", "16g", "1024", "4G", "256M"}
	for _, v := range valid {
		if err := ValidateMemoryArg("mem", v); err != nil {
			t.Errorf("ValidateMemoryArg(%q) unexpected error: %v", v, err)
		}
	}

	invalid := []string{"", " ", "0g", "-1g", "16gb", "abc", "2.5g", "0"}
	for _, v := range invalid {
		if err := ValidateMemoryArg("mem", v); err == nil {
			t.Errorf("ValidateMemoryArg(%q) expected error, got nil", v)
		}
	}
}
