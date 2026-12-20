package ban

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

var (
	ErrBanItemNotFound         = errors.New("ban item not found")
	errDatabaseConnectionIsNil = errors.New("database connection is nil")
)

// Item Item.
type Item struct {
	IP       net.IP    `json:"ip"`
	Until    time.Time `json:"up_to"`
	ByUserID int64     `json:"by_user_id"`
	Reason   string    `json:"reason"`
	Network  bool      `json:"network"`
}

// Repository Main Object.
type Repository struct {
	db *goqu.Database
}

// NewRepository constructor.
func NewRepository(db *goqu.Database) (*Repository, error) {
	if db == nil {
		return nil, errDatabaseConnectionIsNil
	}

	s := &Repository{
		db: db,
	}

	return s, nil
}

// Add IP to list of banned.
func (s *Repository) Add(
	ctx context.Context,
	ip net.IP,
	duration time.Duration,
	byUserID int64,
	reason string,
) error {
	return s.add(ctx, ip.String(), duration, byUserID, reason)
}

// Remove IP from list of banned.
func (s *Repository) Remove(ctx context.Context, ip net.IP) error {
	logging.Info(ip.String() + ": unban")
	_, err := s.db.Delete(schema.IPBanTable).
		Where(schema.IPBanTableIPCol.Eq(ip.String())).
		Executor().
		ExecContext(ctx)

	return errutil.Wrap(err, "ban.Remove: execute statement")
}

// Exists ban list already contains IP.
func (s *Repository) Exists(ctx context.Context, ip net.IP) (bool, error) {
	var exists bool

	success, err := s.db.Select(goqu.V(true)).
		From(schema.IPBanTable).
		Where(
			s.matchAddress(ip),
			schema.IPBanTableUntilCol.Gte(schema.Now()),
		).
		ScanValContext(ctx, &exists)
	if err != nil {
		return false, fmt.Errorf("ban.Exists: scan result: %w", err)
	}

	return success && exists, nil
}

// Get ban info.
func (s *Repository) Get(ctx context.Context, ip net.IP) (*Item, error) {
	var item Item

	st := schema.IPBanRow{}

	success, err := s.db.Select(schema.IPBanTableIPCol, schema.IPBanTableUntilCol, schema.IPBanTableReasonCol,
		schema.IPBanTableByUserIDCol).
		From(schema.IPBanTable).
		Where(s.matchAddress(ip), schema.IPBanTableUntilCol.Gte(schema.Now())).
		Order(schema.IPBanTableUntilCol.Desc()).
		Limit(1).
		Executor().
		ScanStructContext(ctx, &st)
	if err != nil {
		return nil, fmt.Errorf("ban.Get: scan result: %w", err)
	}

	if !success {
		return nil, ErrBanItemNotFound
	}

	item.Until = st.Until
	item.Reason = st.Reason

	if st.ByUserID.Valid {
		item.ByUserID = st.ByUserID.Int64
	}

	if st.PgInet.IsValid() {
		item.IP = net.IP(st.PgInet.Addr().AsSlice())
		item.Network = st.PgInet.Bits() < st.PgInet.Addr().BitLen()
	}

	return &item, nil
}

// GC Garbage Collect.
func (s *Repository) GC(ctx context.Context) (int64, error) {
	ct, err := s.db.Delete(schema.IPBanTable).
		Where(schema.IPBanTableUntilCol.Lt(schema.Now())).
		Executor().ExecContext(ctx)
	if err != nil {
		return 0, fmt.Errorf("ban.GC: execute statement: %w", err)
	}

	affected, err := ct.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("ban.GC: read affected row count: %w", err)
	}

	return affected, nil
}

// Clear removes all collected data.
func (s *Repository) Clear(ctx context.Context) error {
	_, err := s.db.Delete(schema.IPBanTable).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "ban.Clear: execute statement")
}

func (s *Repository) add(
	ctx context.Context,
	address string,
	duration time.Duration,
	byUserID int64,
	reason string,
) error {
	reason = strings.TrimSpace(reason)
	upTo := time.Now().Add(duration)

	ct, err := s.db.Insert(schema.IPBanTable).Rows(goqu.Record{
		schema.IPBanTableIPColName:       address,
		schema.IPBanTableUntilColName:    upTo,
		schema.IPBanTableByUserIDColName: sql.NullInt64{Int64: byUserID, Valid: byUserID > 0},
		schema.IPBanTableReasonColName:   reason,
	}).OnConflict(goqu.DoUpdate(schema.IPBanTableIPColName, goqu.Record{
		schema.IPBanTableUntilColName:    schema.Excluded(schema.IPBanTableUntilColName),
		schema.IPBanTableByUserIDColName: schema.Excluded(schema.IPBanTableByUserIDColName),
		schema.IPBanTableReasonColName:   schema.Excluded(schema.IPBanTableReasonColName),
	})).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("ban.add: execute statement: %w", err)
	}

	affected, err := ct.RowsAffected()
	if err != nil {
		return fmt.Errorf("ban.add: read affected row count: %w", err)
	}

	if affected == 1 {
		logging.Infof("%s was banned. Reason: %s", address, reason)
	}

	return nil
}
