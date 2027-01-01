package descopecel

import (
	"net/netip"
	"reflect"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
)

const IPAddressTypeName = "ipaddress"

// IPAddressType is the CEL type object for ipaddress values.
var IPAddressType = cel.OpaqueType(IPAddressTypeName)

// IPAddressVal wraps a netip.Addr for use in CEL expressions.
type IPAddressVal struct {
	addr netip.Addr
}

// ipParseError is a typed error for IP address parsing failures.
// Callers with a context wrap this into a service error type.
type ipParseError struct {
	ip  string
	err error
}

func (e ipParseError) Error() string { return "invalid IP address " + e.ip + ": " + e.err.Error() }
func (e ipParseError) Unwrap() error { return e.err } // notest

// NewIPAddressVal parses a string into an IPAddressVal.
func NewIPAddressVal(s string) (IPAddressVal, error) {
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return IPAddressVal{}, ipParseError{ip: s, err: err}
	}
	return IPAddressVal{addr: addr}, nil
}

// ConvertToNative implements ref.Val.
func (ip IPAddressVal) ConvertToNative(_ reflect.Type) (interface{}, error) { // notest
	return ip.addr.String(), nil // notest
}

// ConvertToType implements ref.Val.
func (ip IPAddressVal) ConvertToType(typeVal ref.Type) ref.Val { // notest
	if typeVal == types.StringType {
		return types.String(ip.addr.String()) // notest
	}
	if typeVal.TypeName() == IPAddressTypeName {
		return ip // notest
	}
	return types.NewErr("type conversion error from %s to %s", IPAddressTypeName, typeVal.TypeName()) // notest
}

// Equal implements ref.Val.
func (ip IPAddressVal) Equal(other ref.Val) ref.Val {
	otherIP, ok := other.(IPAddressVal)
	if !ok { // notest — CEL type system guarantees both sides are ipaddress
		return types.False // notest
	}
	return types.Bool(ip.addr == otherIP.addr)
}

// Type implements ref.Val.
func (ip IPAddressVal) Type() ref.Type {
	return IPAddressType
}

// Value implements ref.Val.
func (ip IPAddressVal) Value() interface{} { // notest
	return ip.addr.String() // notest
}

// EnvOptions returns the CEL environment options needed to support the ipaddress type.
func EnvOptions() []cel.EnvOption {
	return []cel.EnvOption{
		cel.Types(IPAddressType),
		// string(ip) string — returns the canonical string representation of the IP address
		cel.Function("string",
			cel.Overload(
				"string_ipaddress",
				[]*cel.Type{IPAddressType},
				cel.StringType,
				cel.UnaryBinding(func(val ref.Val) ref.Val {
					ip, ok := val.(IPAddressVal)
					if !ok { // notest
						return types.NewErr("string: argument must be ipaddress") // notest
					}
					return types.String(ip.addr.String())
				}),
			),
		),
		// in_cidr(cidr string) bool — checks if the IP is within the given CIDR range
		cel.Function("in_cidr",
			cel.MemberOverload(
				"ipaddress_in_cidr_string",
				[]*cel.Type{IPAddressType, cel.StringType},
				cel.BoolType,
				cel.BinaryBinding(func(ipVal, cidrVal ref.Val) ref.Val {
					ip, ok := ipVal.(IPAddressVal)
					if !ok { // notest
						return types.NewErr("in_cidr: first argument must be ipaddress") // notest
					}
					cidr, ok := cidrVal.(types.String)
					if !ok { // notest
						return types.NewErr("in_cidr: second argument must be string") // notest
					}
					prefix, err := netip.ParsePrefix(string(cidr))
					if err != nil {
						return types.NewErr("in_cidr: invalid CIDR %q: %v", string(cidr), err)
					}
					return types.Bool(prefix.Contains(ip.addr))
				}),
			),
		),
	}
}
