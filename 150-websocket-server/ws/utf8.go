package ws

// UTF8Validator checks UTF-8 incrementally, so a character split across
// fragments is still accepted, and invalid bytes are caught in the fragment
// where they appear. It rejects overlong forms, surrogates (U+D800..U+DFFF)
// and code points above U+10FFFF, as RFC 3629 requires.
type UTF8Validator struct {
	need   int  // continuation bytes still expected
	lo, hi byte // allowed range for the next continuation byte
}

// Reset clears any partial character.
func (v *UTF8Validator) Reset() { *v = UTF8Validator{} }

// Write feeds more bytes. It returns false as soon as the input can't be
// valid UTF-8 whatever follows; the validator should then be discarded.
func (v *UTF8Validator) Write(p []byte) bool {
	need, lo, hi := v.need, v.lo, v.hi
	for _, b := range p {
		if need == 0 {
			switch {
			case b < 0x80:
				continue
			case b >= 0xC2 && b <= 0xDF:
				need, lo, hi = 1, 0x80, 0xBF
			case b == 0xE0:
				need, lo, hi = 2, 0xA0, 0xBF // no overlong 3-byte forms
			case b == 0xED:
				need, lo, hi = 2, 0x80, 0x9F // no surrogates
			case b >= 0xE1 && b <= 0xEF:
				need, lo, hi = 2, 0x80, 0xBF
			case b == 0xF0:
				need, lo, hi = 3, 0x90, 0xBF // no overlong 4-byte forms
			case b >= 0xF1 && b <= 0xF3:
				need, lo, hi = 3, 0x80, 0xBF
			case b == 0xF4:
				need, lo, hi = 3, 0x80, 0x8F // nothing above U+10FFFF
			default:
				return false
			}
			continue
		}
		if b < lo || b > hi {
			return false
		}
		need, lo, hi = need-1, 0x80, 0xBF
	}
	v.need, v.lo, v.hi = need, lo, hi
	return true
}

// Complete reports whether the input so far ends on a character boundary.
func (v *UTF8Validator) Complete() bool { return v.need == 0 }

// ValidUTF8 checks a whole buffer.
func ValidUTF8(p []byte) bool {
	var v UTF8Validator
	return v.Write(p) && v.Complete()
}
