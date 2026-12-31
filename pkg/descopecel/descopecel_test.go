package descopecel_test

import (
	"errors"
	"reflect"
	"testing"

	"cel.dev/cel-go/cel"
	celtypes "cel.dev/cel-go/common/types"
	"github.com/descope/authzcache/pkg/descopecel"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// eval runs a condition over ipaddress params, the way a schema condition is evaluated
func eval(t *testing.T, expression string, ips map[string]string) (any, error) {
	options := descopecel.EnvOptions()
	vars := map[string]any{}
	for name, ip := range ips {
		options = append(options, cel.Variable(name, descopecel.IPAddressType))
		value, ok := descopecel.CoerceContextValue(descopecel.IPAddressTypeName, ip)
		require.True(t, ok)
		vars[name] = value
	}
	env, err := cel.NewEnv(options...)
	require.NoError(t, err)
	ast, issues := env.Compile(expression)
	require.NoError(t, issues.Err())
	program, err := env.Program(ast)
	require.NoError(t, err)
	result, _, err := program.Eval(vars)
	if err != nil {
		return nil, err
	}
	return result.Value(), nil
}

func TestIPAddressExpressions(t *testing.T) {
	for name, tc := range map[string]struct {
		expression string
		ips        map[string]string
		expected   bool
	}{
		"in range":           {`ip.in_cidr("10.20.0.0/16")`, map[string]string{"ip": "10.20.1.42"}, true},
		"out of range":       {`ip.in_cidr("10.20.0.0/16")`, map[string]string{"ip": "192.168.1.1"}, false},
		"IPv6 in range":      {`ip.in_cidr("2001:db8::/32")`, map[string]string{"ip": "2001:db8::1"}, true},
		"equal":              {`a == b`, map[string]string{"a": "10.0.0.1", "b": "10.0.0.1"}, true},
		"not equal":          {`a == b`, map[string]string{"a": "10.0.0.1", "b": "10.0.0.2"}, false},
		"string in list":     {`string(ip) in ["10.0.0.1", "192.168.1.1"]`, map[string]string{"ip": "10.0.0.1"}, true},
		"string not in list": {`string(ip) in ["10.0.0.1", "192.168.1.1"]`, map[string]string{"ip": "172.16.0.1"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			result, err := eval(t, tc.expression, tc.ips)
			require.NoError(t, err)
			assert.Equal(t, tc.expected, result)
		})
	}

	_, err := eval(t, `ip.in_cidr("not-a-cidr")`, map[string]string{"ip": "10.20.1.42"})
	require.ErrorContains(t, err, "invalid CIDR")
}

func TestCoerceContextValue(t *testing.T) {
	ip, err := descopecel.NewIPAddressVal("10.0.0.1")
	require.NoError(t, err)
	for name, tc := range map[string]struct {
		dslType  string
		raw      any
		expected any
		ok       bool
	}{
		"ip":                   {"ipaddress", "10.0.0.1", ip, true},
		"invalid ip":           {"ipaddress", "not-an-ip", nil, false},
		"ip that is a number":  {"ipaddress", 1.0, nil, false},
		"int":                  {"int", 5.0, int64(5), true}, // JSON numbers are always decoded as float64
		"int with a fraction":  {"int", 5.5, nil, false},
		"int that is a string": {"int", "5", "5", true},
		"other type":           {"string", "a", "a", true},
	} {
		t.Run(name, func(t *testing.T) {
			value, ok := descopecel.CoerceContextValue(tc.dslType, tc.raw)
			assert.Equal(t, tc.ok, ok)
			assert.Equal(t, tc.expected, value)
		})
	}
}

func TestIPAddressVal(t *testing.T) {
	ip, err := descopecel.NewIPAddressVal("10.0.0.1")
	require.NoError(t, err)
	assert.Equal(t, "10.0.0.1", ip.Value())
	native, err := ip.ConvertToNative(reflect.TypeFor[string]())
	require.NoError(t, err)
	assert.Equal(t, "10.0.0.1", native)
	assert.Equal(t, celtypes.String("10.0.0.1"), ip.ConvertToType(celtypes.StringType))
	assert.Equal(t, ip, ip.ConvertToType(descopecel.IPAddressType))
	assert.True(t, celtypes.IsError(ip.ConvertToType(celtypes.IntType)))

	_, err = descopecel.NewIPAddressVal("not-an-ip")
	require.Error(t, err)
	assert.Error(t, errors.Unwrap(err)) // callers can match the netip error
}
