package statistics

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/statistics"
	"github.com/autowp/goautowp/internal/util"
	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

const dayDuration = 24 * time.Hour

var colors = []string{
	"#FF0000",
	"#00FF00",
	"#0000FF",
	"#FFFF00",
	"#FF00FF",
	"#00FFFF",
	"#880000",
	"#008800",
	"#000088",
	"#888800",
	"#880088",
	"#008888",
}

type Server struct {
	pb.UnimplementedStatisticsServer

	repository  *statistics.Repository
	aboutConfig config.AboutConfig
}

func NewServer(
	repository *statistics.Repository,
	aboutConfig config.AboutConfig,
) *Server {
	return &Server{
		repository:  repository,
		aboutConfig: aboutConfig,
	}
}

func (s *Server) GetAboutData(
	ctx context.Context,
	_ *emptypb.Empty,
) (*pb.AboutDataResponse, error) {
	response := pb.AboutDataResponse{
		Developer:      s.aboutConfig.Developer,
		FrTranslator:   s.aboutConfig.FrTranslator,
		ZhTranslator:   s.aboutConfig.ZhTranslator,
		BeTranslator:   s.aboutConfig.BeTranslator,
		PtBrTranslator: s.aboutConfig.PtBrTranslator,
	}

	group, lookupCtx := errgroup.WithContext(ctx)

	group.Go(func() error {
		var err error

		response.TotalUsers, err = s.totalUsers(lookupCtx)

		return err
	})

	group.Go(func() error {
		var err error

		response.Contributors, err = s.repository.Contributors(lookupCtx)

		return errutil.Wrap(err, "statistics.GetAboutData: Contributors")
	})

	group.Go(func() error {
		var err error

		response.TotalPictures, response.PicturesSize, err = s.picturesStat(lookupCtx)

		return err
	})

	group.Go(func() error {
		var err error

		response.TotalItems, err = s.totalItems(lookupCtx)

		return err
	})

	group.Go(func() error {
		var err error

		response.TotalComments, err = s.totalComments(lookupCtx)

		return err
	})

	if err := group.Wait(); err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &response, nil
}

func (s *Server) GetPulse(
	ctx context.Context,
	in *pb.PulseRequest,
) (*pb.PulseResponse, error) {
	window := pulseWindowAt(time.Now().UTC(), in.GetPeriod())

	rows, err := s.repository.Pulse(ctx, window.from, window.to, window.grouping)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return window.response(rows), nil
}

type pulseWindow struct {
	from, to time.Time
	grouping statistics.PulseGrouping
	labels   []string
}

func pulseWindowAt(now time.Time, period pb.PulseRequest_Period) pulseWindow {
	var (
		window       pulseWindow
		step         time.Duration
		days, months int
		format       string
	)

	switch period { //nolint:exhaustive // Unrecognized periods use the daily view.
	case pb.PulseRequest_YEAR:
		window.grouping = statistics.PulseGroupMonth
		window.to = time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, time.UTC)
		window.from = window.to.AddDate(-1, 0, 0)
		months = 1
		format = "2006-01"
	case pb.PulseRequest_MONTH:
		window.grouping = statistics.PulseGroupDay
		window.to = now.Truncate(dayDuration).AddDate(0, 0, 1)
		window.from = window.to.AddDate(0, 0, -30)
		days = 1
		format = time.DateOnly
	default:
		window.grouping = statistics.PulseGroupHour
		window.to = now.Truncate(time.Hour).Add(time.Hour)
		window.from = window.to.Add(-dayDuration)
		step = time.Hour
		format = "2006-01-02 15"
	}

	for current := window.from; current.Before(window.to); current = current.AddDate(0, months, days).Add(step) {
		window.labels = append(window.labels, current.Format(format))
	}

	return window
}

func (w pulseWindow) response(rows []schema.StatisticsPulseRow) *pb.PulseResponse {
	response := &pb.PulseResponse{Labels: w.labels}

	positions := make(map[string]int, len(w.labels))
	for index, label := range w.labels {
		positions[label] = index
	}

	byUser := make(map[int64]*pb.PulseGrid)

	for _, row := range rows {
		index, ok := positions[row.Date]
		if !ok {
			continue
		}

		series := byUser[row.UserID]
		if series == nil {
			color := colors[len(response.GetGrid())%len(colors)]
			if row.UserID == 0 {
				color = "#777777"
			}

			series = &pb.PulseGrid{UserId: row.UserID, Color: color, Line: make([]float32, len(w.labels))}
			byUser[row.UserID] = series
			response.Grid = append(response.Grid, series)
			response.Legend = append(response.Legend, &pb.PulseLegend{UserId: row.UserID, Color: color})
		}

		series.Line[index] = row.Value
	}

	return response
}

func (s *Server) totalUsers(ctx context.Context) (int32, error) {
	result, err := s.repository.TotalUsers(ctx)
	if err != nil {
		return 0, fmt.Errorf("statistics.totalUsers: TotalUsers: %w", err)
	}

	count, err := util.Count32(result)

	return count, errutil.Wrap(err, "statistics.totalUsers: Count32")
}

func (s *Server) picturesStat(ctx context.Context) (int32, int32, error) {
	picsStat, err := s.repository.PictureStats(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("statistics.picturesStat: PictureStats: %w", err)
	}

	size := math.Round(picsStat.Size.Float64)
	if math.IsNaN(size) || size < 0 || size > math.MaxInt32 {
		return 0, 0, util.ErrCountOutOfRange
	}

	return picsStat.Count, int32(size), nil
}

func (s *Server) totalItems(ctx context.Context) (int32, error) {
	result, err := s.repository.TotalItems(ctx)
	if err != nil {
		return 0, fmt.Errorf("statistics.totalItems: TotalItems: %w", err)
	}

	count, err := util.Count32(result)

	return count, errutil.Wrap(err, "statistics.totalItems: Count32")
}

func (s *Server) totalComments(ctx context.Context) (int32, error) {
	result, err := s.repository.TotalComments(ctx)
	if err != nil {
		return 0, fmt.Errorf("statistics.totalComments: TotalComments: %w", err)
	}

	count, err := util.Count32(result)

	return count, errutil.Wrap(err, "statistics.totalComments: Count32")
}
