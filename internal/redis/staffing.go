package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
)

// replaceStaffing writes a field's staffing if it is still at the revision the
// writer read. KEYS[1] is a hash {rev, body}; ARGV: expected revision, body,
// TTL ms. A key nobody has written is revision 0.
var replaceStaffing = redisgo.NewScript(`
local current = redis.call('HGET', KEYS[1], 'rev')
if not current then current = '0' end
if current ~= ARGV[1] then
    return 0
end
redis.call('HSET', KEYS[1], 'rev', tostring(tonumber(ARGV[1]) + 1), 'body', ARGV[2])
redis.call('PEXPIRE', KEYS[1], ARGV[3])
return 1
`)

// staffingKept is how long a field's staffing outlives the last console to
// check it. A field nobody has asked about for that long is quiet, and a
// record that has gone is combined: a dead console cannot leave a field split.
const staffingKept = 2 * time.Hour

// StaffingStore is routing.Staffing over Redis: one hash per field and role,
// key("staffing", <facility>, <role>), fenced by a revision.
type StaffingStore struct {
	redis *Client
}

func NewStaffingStore(client *Client) *StaffingStore { return &StaffingStore{redis: client} }

func (s *StaffingStore) key(facility string, role contract.Role) string {
	return s.redis.Key("staffing", strings.ToUpper(strings.TrimSpace(facility)), string(role))
}

// Staffed is the record, or the zero record at revision 0 where none exists.
func (s *StaffingStore) Staffed(ctx context.Context, facility string, role contract.Role) (routing.Staffed, error) {
	fields, err := s.redis.Raw().HGetAll(ctx, s.key(facility, role)).Result()
	if err != nil {
		return routing.Staffed{}, fmt.Errorf("redis staffing: read %s %s: %w", facility, role, err)
	}
	var record routing.Staffed
	if body := fields["body"]; body != "" {
		if err := json.Unmarshal([]byte(body), &record); err != nil {
			return routing.Staffed{}, fmt.Errorf("redis staffing: decode %s %s: %w", facility, role, err)
		}
	}
	if rev := fields["rev"]; rev != "" {
		if record.Revision, err = strconv.ParseInt(rev, 10, 64); err != nil {
			return routing.Staffed{}, fmt.Errorf("redis staffing: revision of %s %s: %w", facility, role, err)
		}
	}
	return record, nil
}

// Replace writes next if the record is still at revision.
func (s *StaffingStore) Replace(ctx context.Context, facility string, role contract.Role, revision int64, next routing.Staffed) (bool, error) {
	if strings.TrimSpace(facility) == "" || role == "" {
		return false, errors.New("redis staffing: a record needs a facility and a role")
	}
	body, err := json.Marshal(next)
	if err != nil {
		return false, fmt.Errorf("redis staffing: encode %s %s: %w", facility, role, err)
	}
	written, err := replaceStaffing.Run(ctx, s.redis.Raw(), []string{s.key(facility, role)},
		strconv.FormatInt(revision, 10), string(body), staffingKept.Milliseconds()).Int()
	if err != nil {
		return false, fmt.Errorf("redis staffing: replace %s %s: %w", facility, role, err)
	}
	return written == 1, nil
}

var _ routing.Staffing = (*StaffingStore)(nil)
