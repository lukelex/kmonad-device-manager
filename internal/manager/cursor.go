package manager

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"strings"
	"unicode/utf8"
)

func resumeToken(server string, event uint64) string {
	buf := binary.BigEndian.AppendUint64([]byte{1}, event)
	return base64.RawURLEncoding.EncodeToString(append(buf, server...))
}
func decodeCursor(token string) (eventsSubscribeParams, error) {
	data, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(data) < 10 || len(data) > 265 || data[0] != 1 || !utf8.Valid(data[9:]) || strings.TrimSpace(string(data[9:])) == "" {
		return eventsSubscribeParams{}, fmt.Errorf("invalid event cursor")
	}
	id := binary.BigEndian.Uint64(data[1:9])
	return eventsSubscribeParams{AfterEventID: &id, AfterServerID: string(data[9:])}, nil
}
func init() {
	commandHelp = append(commandHelp, describe("events subscribe", "events subscribe --cursor CURSOR", "Resume after the snapshot or event cursor instead of supplying --after and --server. On manager.resync_required fetch a fresh snapshot.", "Emits one JSON event per line with cursor. Resynchronization exits 0.", "events subscribe --cursor AQAAAAAAAAAqc3J2XzAxMjM", "--cursor CURSOR", "Opaque snapshot event_cursor.cursor or event cursor; cannot be combined with other cursor options."))
}
