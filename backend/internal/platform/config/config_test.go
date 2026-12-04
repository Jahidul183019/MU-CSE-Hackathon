package config

import "testing"

func TestEnvInt32(t *testing.T) {
	v := int32(10)
	t.Setenv("DB_MAX_CONNS_API", "")
	if err := envInt32("DB_MAX_CONNS_API", &v); err != nil || v != 10 {
		t.Fatalf("unset must keep the default: v=%d err=%v", v, err)
	}
	t.Setenv("DB_MAX_CONNS_API", " 3 ")
	if err := envInt32("DB_MAX_CONNS_API", &v); err != nil || v != 3 {
		t.Fatalf("want 3: v=%d err=%v", v, err)
	}
	for _, bad := range []string{"0", "-2", "many"} {
		t.Setenv("DB_MAX_CONNS_API", bad)
		if err := envInt32("DB_MAX_CONNS_API", &v); err == nil {
			t.Fatalf("%q must be rejected", bad)
		}
	}
}
