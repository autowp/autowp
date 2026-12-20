package traffic

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/autowp/goautowp/internal/ban"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

const (
	autowhitelistLimit  = 1000
	banByUserID         = 9
	hoursInDay          = 24
	halfDay             = time.Hour * hoursInDay / 2
	hourlyLimitDuration = time.Hour * 5 * hoursInDay
	dailyLimitDuration  = time.Hour * 10 * hoursInDay
	dailyLimit          = 200000
	hourlyLimit         = 40000
	tenMinsLimit        = 10000
	oneMinLimit         = 2000
)

// Repository Main Object.
type Repository struct {
	Monitoring *Monitoring
	Whitelist  *Whitelist
	Ban        *ban.Repository
}

// AutobanProfile AutobanProfile.
type AutobanProfile struct {
	Limit  int
	Reason string
	Group  []any
	Time   time.Duration
}

// AutobanProfiles AutobanProfiles.
var AutobanProfiles = []AutobanProfile{
	{
		Limit:  dailyLimit,
		Reason: "daily limit",
		Group:  []any{},
		Time:   dailyLimitDuration,
	},
	{
		Limit:  hourlyLimit,
		Reason: "hourly limit",
		Group:  []any{schema.IPMonitoringTableHourCol},
		Time:   hourlyLimitDuration,
	},
	{
		Limit:  tenMinsLimit,
		Reason: "ten min limit",
		Group: []any{
			schema.IPMonitoringTableHourCol,
			schema.IPMonitoringTableTenminuteCol,
		},
		Time: time.Hour * hoursInDay,
	},
	{
		Limit:  oneMinLimit,
		Reason: "min limit",
		Group: []any{
			schema.IPMonitoringTableHourCol,
			schema.IPMonitoringTableTenminuteCol,
			schema.IPMonitoringTableMinuteCol,
		},
		Time: halfDay,
	},
}

// APITrafficBlacklistPostRequestBody APITrafficBlacklistPostRequestBody.
type APITrafficBlacklistPostRequestBody struct {
	IP     net.IP `json:"ip"`
	Period int    `json:"period"`
	Reason string `json:"reason"`
}

type APITrafficWhitelistPostRequestBody struct {
	IP net.IP `json:"ip"`
}

// NewRepository constructor.
func NewRepository(
	pool *goqu.Database,
	ban *ban.Repository,
) (*Repository, error) {
	monitoring, err := NewMonitoring(pool)
	if err != nil {
		logging.Error(err)

		return nil, err
	}

	whitelist, err := NewWhitelist(pool)
	if err != nil {
		logging.Error(err)

		return nil, err
	}

	return &Repository{
		Monitoring: monitoring,
		Whitelist:  whitelist,
		Ban:        ban,
	}, nil
}

func (s *Repository) AutoBanByProfile(ctx context.Context, profile AutobanProfile) error {
	ips, err := s.Monitoring.ListByBanProfile(ctx, profile)
	if err != nil {
		return err
	}

	for _, ip := range ips {
		if err := s.AutoWhitelistIP(ctx, ip); err != nil {
			logging.Errorf("autoban: skip %s: crawler verification failed: %v", ip, err)

			continue
		}

		exists, err := s.Whitelist.Exists(ctx, ip)
		if err != nil {
			return err
		}

		if exists {
			continue
		}

		active, err := s.Ban.Exists(ctx, ip)
		if err != nil {
			return fmt.Errorf("traffic.AutoBanByProfile: Exists: %w", err)
		}

		if active {
			continue
		}

		if err := s.Ban.Add(ctx, ip, profile.Time, banByUserID, profile.Reason); err != nil {
			return fmt.Errorf("traffic.AutoBanByProfile: Add: %w", err)
		}

		logging.Warnf(
			"autoban: ip=%s reason=%q threshold=%d duration=%s",
			ip,
			profile.Reason,
			profile.Limit,
			profile.Time,
		)
	}

	return nil
}

func (s *Repository) AutoBan(ctx context.Context) error {
	for _, profile := range AutobanProfiles {
		if err := s.AutoBanByProfile(ctx, profile); err != nil {
			return err
		}
	}

	for _, profile := range NetworkAutobanProfiles {
		if err := s.AutoBanNetworksByProfile(ctx, profile); err != nil {
			return err
		}
	}

	return nil
}

func (s *Repository) AutoWhitelist(ctx context.Context) error {
	sources, err := s.Monitoring.Sources(ctx)
	if err != nil {
		return err
	}

	items, err := s.Monitoring.listOfTop(ctx, autowhitelistLimit, true)
	if err != nil {
		return err
	}

	for _, item := range items {
		logging.Infof("Check IP %v", item.IP.String())

		if err = s.AutoWhitelistIP(ctx, item.IP); err != nil {
			return err
		}

		matched, sourceID, err := matchSource(ctx, net.DefaultResolver, item.IP, sources)
		if err != nil {
			return err
		}

		if matched {
			if _, err := s.Whitelist.recordSource(ctx, item.IP, sourceID); err != nil {
				return err
			}
		}
	}

	return nil
}

func (s *Repository) AutoWhitelistIP(ctx context.Context, ip net.IP) error {
	ipText := ip.String()

	inWhitelist, err := s.Whitelist.Exists(ctx, ip)
	if err != nil {
		return err
	}

	if inWhitelist {
		if err := s.Ban.Remove(ctx, ip); err != nil {
			return fmt.Errorf("traffic.AutoWhitelistIP: Remove: %w", err)
		}

		return nil
	}

	match, desc, err := matchCrawler(ctx, net.DefaultResolver, ip)
	if err != nil {
		return err
	}

	if !match {
		return nil
	}

	if err = s.Whitelist.addVerified(ctx, ip, desc); err != nil {
		return err
	}

	if err = s.Ban.Remove(ctx, ip); err != nil {
		return fmt.Errorf("traffic.AutoWhitelistIP: Remove: %w", err)
	}

	logging.Info(ipText + ": whitelisted")

	return nil
}
