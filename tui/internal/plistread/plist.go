// Package plistread safely decodes the XML and binary property lists used
// by read-only application diagnostics.
package plistread

import (
	"bytes"
	"encoding/binary"
	"errors"

	"howett.net/plist"
)

// Decode reads a top-level dictionary, rejecting malformed or unsupported
// formats before any values can be reported.
func Decode(data []byte, actual *map[string]any) (err error) {
	// Malformed local metadata must not become a stack trace containing paths.
	defer func() {
		if recover() != nil {
			err = errors.New("invalid plist")
		}
	}()
	if bytes.HasPrefix(data, []byte("bplist")) && !validBinaryTable(data) {
		return errors.New("invalid binary plist")
	}
	format, err := plist.Unmarshal(data, actual)
	if err != nil {
		return err
	}
	if format != plist.XMLFormat && format != plist.BinaryFormat {
		return errors.New("unsupported plist format")
	}
	return nil
}

// Reject impossible binary offset tables before the library allocates objects.
// The byte cap alone would not protect against a forged 64-bit object count.
func validBinaryTable(data []byte) bool {
	if len(data) < 40 {
		return false
	}
	end := uint64(len(data) - 32)
	trailer := data[end:]
	offsetSize, refSize := uint64(trailer[6]), uint64(trailer[7])
	count := binary.BigEndian.Uint64(trailer[8:16])
	top := binary.BigEndian.Uint64(trailer[16:24])
	offset := binary.BigEndian.Uint64(trailer[24:32])
	return offsetSize >= 1 && offsetSize <= 8 && refSize >= 1 && refSize <= 8 &&
		offset >= 9 && offset < end && count > 0 && count <= 1<<20 && top < count &&
		(end-offset)%offsetSize == 0 && count == (end-offset)/offsetSize
}
