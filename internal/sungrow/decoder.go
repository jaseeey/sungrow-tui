package sungrow

import (
	"encoding/binary"
	"strings"
)

// U32 decodes the two registers starting at index i. Sungrow sends the low word first.
func U32(b []byte, i int) uint32 {
	return uint32(U16(b, i+1))<<16 | uint32(U16(b, i))
}

// U16 decodes the register at index i.
func U16(b []byte, i int) uint16 {
	return binary.BigEndian.Uint16(b[i*2:])
}

// ASCIIFromRegs decodes a string padded with trailing NULs or whitespace.
func ASCIIFromRegs(b []byte) string {
	return strings.TrimRight(string(b), "\x00 \t\r\n")
}
