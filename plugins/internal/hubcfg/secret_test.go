package hubcfg

import "testing"

func TestIsSecretKey(t *testing.T) {
	secret := []string{"token", "ModelScopeToken", "api_key", "DB_PASSWORD", "passwd", "credential_ref", "client-secret"}
	for _, k := range secret {
		if !IsSecretKey(k) {
			t.Errorf("%q 应识别为凭据字段", k)
		}
	}
	plain := []string{"endpoint", "model", "timeout_sec", "concurrency", "dir", ""}
	for _, k := range plain {
		if IsSecretKey(k) {
			t.Errorf("%q 不应识别为凭据字段", k)
		}
	}
}

func TestMaskSecret(t *testing.T) {
	if got := MaskSecret(""); got != "" {
		t.Fatalf("空值应原样返回空串, got %q", got)
	}
	if got := MaskSecret("abc"); got != "***" {
		t.Fatalf("短密钥不应露出片段, got %q", got)
	}
	if got := MaskSecret("sk-secret-1234"); got != "***1234" {
		t.Fatalf("长密钥只应露末四位, got %q", got)
	}
}
