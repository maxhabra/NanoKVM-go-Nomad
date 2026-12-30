package proto

import "testing"

func TestMouseJigglerDurationValidation(t *testing.T) {
	hours := int32(1)
	on := true
	zero, seconds, negative, overflow := int64(0), int64(55), int64(-1), int64(2147483647*3600+1)
	for _, tc := range []struct {
		req   SetMouseJigglerReq
		valid bool
	}{
		{SetMouseJigglerReq{}, true},
		{SetMouseJigglerReq{Enabled: &on}, true},
		{SetMouseJigglerReq{StartMs: &zero}, true},
		{SetMouseJigglerReq{StartMs: &seconds}, true},
		{SetMouseJigglerReq{StartMs: &negative}, false},
		{SetMouseJigglerReq{StartMs: &zero, Enabled: &on}, false},
		{SetMouseJigglerReq{StartMs: &seconds, MaxSeconds: &zero}, false},
		{SetMouseJigglerReq{MaxHours: &hours}, true},
		{SetMouseJigglerReq{MaxSeconds: &seconds}, true},
		{SetMouseJigglerReq{MaxSeconds: &zero}, true},
		{SetMouseJigglerReq{MaxSeconds: &negative}, false},
		{SetMouseJigglerReq{MaxSeconds: &overflow}, false},
		{SetMouseJigglerReq{MaxHours: &hours, MaxSeconds: &zero}, false},
	} {
		if err := ValidateRequest(&tc.req); (err == nil) != tc.valid {
			t.Errorf("unexpected validation result for %+v: %v", tc.req, err)
		}
	}
}
