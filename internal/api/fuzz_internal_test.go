package api

import "testing"

func FuzzHasDuplicateJSONKeys(f *testing.F) {
	f.Add([]byte(`{"query":"a"}`))
	f.Add([]byte(`{"query":"a","Query":"b"}`))
	f.Add([]byte(`{"near":{"lat":0,"lat":1,"lon":2}}`))
	f.Add([]byte(`[[[[1]]]]`))
	f.Add([]byte(`not json`))
	f.Fuzz(func(_ *testing.T, data []byte) {
		_ = hasDuplicateJSONKeys(data)
	})
}
