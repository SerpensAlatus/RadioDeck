package ax25

// ControlName recognizes modulo-independent frame types. Treat SABME as
// distinct from SABM. N(S), N(R) and PID require a known link modulus.
func ControlName(control byte) string {
	switch {
	case control&1 == 0:
		return "I"
	case control&15 == 1:
		return "RR"
	case control&15 == 5:
		return "RNR"
	case control&15 == 9:
		return "REJ"
	case control&15 == 13:
		return "SREJ"
	}
	switch control &^ 0x10 {
	case 0x2f:
		return "SABM"
	case 0x6f:
		return "SABME"
	case 0x63:
		return "UA"
	case 0x43:
		return "DISC"
	case 0x0f:
		return "DM"
	case 0x87:
		return "FRMR"
	case 0x03:
		return "UI"
	}
	return "U"
}
