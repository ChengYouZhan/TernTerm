package device

import "testing"

type recorder struct{ n int }

func (r *recorder) Emit(string, ...any) { r.n++ }

func TestRegistryEmitsOnlyOnChange(t *testing.T) {
	rec := &recorder{}
	reg := NewRegistry(rec)
	reg.Replace(KindSerial, nil)
	reg.Replace(KindSerial, []Device{{ID: "COM3", Kind: KindSerial}})
	reg.Replace(KindSerial, []Device{{ID: "COM3", Kind: KindSerial}})
	reg.Replace(KindSerial, nil)
	if rec.n != 2 {
		t.Errorf("emits = %d, want 2 (add + remove)", rec.n)
	}
}
