package probe

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math/bits"
	"strings"
)

func videoIdentifier(s probeStreamEntry) string {
	if s.CodecName == "vp9" {
		// A short VP9 identifier is only safe for the common 8-bit profile.
		if (s.Profile == "0" || s.Profile == "Profile 0") && s.PixFmt == "yuv420p" {
			if s.Level > 0 {
				return fmt.Sprintf("vp09.00.%02d.08", s.Level)
			}
			return "vp9"
		}
		return ""
	}
	return codecFromRecord(s.CodecName, s.ExtraData)
}

// The first 16 bytes of ffprobe's hexadecimal dump contain all fields
// needed for the RFC 6381 string. Never send raw extradata to the client.
func codecFromRecord(codec, dump string) string {
	_, line, ok := strings.Cut(strings.TrimSpace(dump), ": ")
	if !ok {
		return ""
	}
	line, _, _ = strings.Cut(line, "\n")
	line, _, _ = strings.Cut(line, "  ")
	record, err := hex.DecodeString(strings.ReplaceAll(line, " ", ""))
	if err != nil || len(record) < 4 {
		return ""
	}
	switch {
	case codec == "h264" && record[0] == 1:
		return fmt.Sprintf("avc1.%02X%02X%02X", record[1], record[2], record[3])
	case codec == "av1" && record[0] == 0x81:
		depth := 8
		if record[2]&0x40 != 0 {
			depth = 10
			if record[2]&0x20 != 0 {
				depth = 12
			}
		}
		tier := "M"
		if record[2]&0x80 != 0 {
			tier = "H"
		}
		return fmt.Sprintf("av01.%d.%02d%s.%02d", record[1]>>5, record[1]&31, tier, depth)
	case codec == "hevc" && record[0] == 1 && len(record) >= 13:
		space := []string{"", "A", "B", "C"}[record[1]>>6]
		tier := "L"
		if record[1]&0x20 != 0 {
			tier = "H"
		}
		compatibility := bits.Reverse32(binary.BigEndian.Uint32(record[2:6]))
		name := fmt.Sprintf("hvc1.%s%d.%X.%s%d", space, record[1]&31, compatibility, tier, record[12])
		end := 12
		for end > 6 && record[end-1] == 0 {
			end--
		}
		for _, value := range record[6:end] {
			name += fmt.Sprintf(".%02X", value)
		}
		return name
	}
	return ""
}
