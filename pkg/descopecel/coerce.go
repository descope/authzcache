package descopecel

import "math"

// CoerceContextValue converts a JSON/structpb-decoded request-context value to the Go type cel-go
// expects for the declared DSL param type. It returns ok=false when the value cannot represent the
// declared type (a non-integral float for an int param, or a non-string ipaddress). Values whose
// type needs no adjustment pass through unchanged.
func CoerceContextValue(dslType string, raw any) (any, bool) {
	switch dslType {
	case IPAddressTypeName:
		s, ok := raw.(string)
		if !ok {
			return nil, false
		}
		v, err := NewIPAddressVal(s)
		if err != nil {
			return nil, false
		}
		return v, true
	case "int":
		// structpb encodes all numbers as float64; a non-float passes through to cel-go unchanged.
		f, ok := raw.(float64)
		if !ok {
			return raw, true
		}
		if math.Trunc(f) != f {
			return nil, false
		}
		return int64(f), true
	default:
		return raw, true
	}
}
