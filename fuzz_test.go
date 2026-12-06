package maps_test

import (
	"encoding/json"
	"testing"

	maps "github.com/villefridus-ii-gitau/kenya-maps"
)

func FuzzPointUnmarshalJSON(f *testing.F) {
	f.Add([]byte(`{"lat":-1.2921,"lon":36.8219}`))
	f.Add([]byte(`{"lat":91,"lon":0}`))
	f.Add([]byte(`{"lat":-1.29}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(`null`))
	f.Fuzz(func(t *testing.T, data []byte) {
		var p maps.Point
		if err := json.Unmarshal(data, &p); err == nil {
			if err := p.Validate(); err != nil {
				t.Fatalf("unmarshaled invalid point %+v: %v", p, err)
			}
		}
	})
}

func FuzzDecodePolyline6(f *testing.F) {
	f.Add(encodePolyline6([]maps.Point{{Lat: -1.2921, Lon: 36.8219}, {Lat: -1.2647, Lon: 36.8019}}))
	f.Add("")
	f.Add("~~~~~")
	f.Add("_p~iF~ps|U_ulLnnqC_mqNvxq`@")
	f.Fuzz(func(t *testing.T, encoded string) {
		points, err := maps.DecodePolyline6(encoded)
		if err != nil {
			return
		}
		for i, p := range points {
			if err := p.Validate(); err != nil {
				t.Fatalf("decoded invalid point %d (%+v): %v", i, p, err)
			}
		}
	})
}

func FuzzSearchRequestValidate(f *testing.F) {
	f.Add("Nairobi Hospital", "en", 5)
	f.Add("  ab  ", "sw", 1)
	f.Add("a", "", 0)
	f.Add("bad\nquery", "EN", 99)
	f.Fuzz(func(t *testing.T, query, lang string, limit int) {
		req := maps.SearchRequest{Query: query, Lang: lang, Limit: limit}
		_ = req.Validate()
	})
}

func FuzzProfileNormalize(f *testing.F) {
	f.Add("auto")
	f.Add(" Car ")
	f.Add("motor-scooter")
	f.Add("airplane")
	f.Fuzz(func(t *testing.T, s string) {
		profile, err := maps.Profile(s).Normalize()
		if err != nil {
			return
		}
		if err := profile.Validate(); err != nil {
			t.Fatalf("Normalize(%q) = %q which does not validate: %v", s, profile, err)
		}
	})
}

func FuzzNormalizeLangCode(f *testing.F) {
	f.Add("en")
	f.Add("EN-us")
	f.Add("eng")
	f.Fuzz(func(t *testing.T, s string) {
		lang, err := maps.NormalizeLangCode(s)
		if err != nil {
			return
		}
		req := maps.SearchRequest{Query: "Nairobi", Lang: lang}
		if err := req.Validate(); err != nil {
			t.Fatalf("NormalizeLangCode(%q) = %q which does not validate: %v", s, lang, err)
		}
	})
}

func FuzzValidateToken(f *testing.F) {
	f.Add("test-only-token-0123456789abcdefghijklmnopqrstuvwxyz")
	f.Add("short")
	f.Add("has space in token 0123456789abcdef")
	f.Fuzz(func(t *testing.T, token string) {
		_ = maps.ValidateToken(token)
	})
}
