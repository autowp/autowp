package integration

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/emptypb"
)

func TestGetVODData(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewDonationsClient(conn)

	response, err := client.GetVODData(ctx, &emptypb.Empty{})
	require.NoError(t, err)
	require.NotEmpty(t, response)
	require.NotEmpty(t, response.GetDates())
	require.NotEmpty(t, response.GetSum())

	router, err := cnt.PublicRouter(ctx)
	require.NoError(t, err)

	res := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v3/donations/vehicle-of-the-day", nil)
	router.ServeHTTP(res, req)
	require.Equal(t, http.StatusOK, res.Code)

	var calendar pb.VODDataResponse
	require.NoError(t, protojson.Unmarshal(res.Body.Bytes(), &calendar))
	require.Equal(t, response.GetSum(), calendar.GetSum())
	require.Len(t, calendar.GetDates(), len(response.GetDates()))

	for _, day := range calendar.GetDates() {
		require.NotNil(t, day.GetDate())
		require.Equal(t, "00:00:00", day.GetDate().AsTime().Format(time.TimeOnly))
	}
}

func TestGetTransactions(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()

	postgresDB, err := sql.Open("postgres", cfg.PostgresDSN)
	require.NoError(t, err)
	postgresDB.SetMaxOpenConns(2)
	t.Cleanup(func() { require.NoError(t, postgresDB.Close()) })

	db := goqu.New("postgres", postgresDB)

	_, err = db.Insert(schema.TransactionTable).
		Rows(goqu.Record{
			schema.TransactionTableSumColName:         10,
			schema.TransactionTableCurrencyColName:    "EUR",
			schema.TransactionTableDateColName:        goqu.L("NOW()"),
			schema.TransactionTableContributorColName: "Contributor",
			schema.TransactionTablePurposeColName:     "Purpose",
		}).
		Executor().ExecContext(ctx)
	require.NoError(t, err)

	client := pb.NewDonationsClient(conn)

	r, err := client.GetTransactions(ctx, &emptypb.Empty{})
	require.NoError(t, err)
	require.NotEmpty(t, r)

	router, err := cnt.PublicRouter(ctx)
	require.NoError(t, err)

	res := httptest.NewRecorder()
	router.ServeHTTP(res, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v3/donations/transactions", nil))
	require.Equal(t, http.StatusOK, res.Code)

	var transactions pb.DonationsTransactionsResponse
	require.NoError(t, protojson.Unmarshal(res.Body.Bytes(), &transactions))
	require.True(t, slices.ContainsFunc(transactions.GetItems(), func(item *pb.DonationsTransaction) bool {
		return item.GetSum() == 10 && item.GetCurrency() == "EUR" && item.GetPurpose() == "Purpose" &&
			item.GetCreateTime() != nil
	}))
}
