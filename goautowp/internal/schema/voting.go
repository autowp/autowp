package schema

import (
	"database/sql"
	"time"

	"github.com/doug-martin/goqu/v9"
)

const (
	VotingTableName         = "voting"
	VotingTableVotesColName = "votes"
)

var (
	VotingTable                = goqu.T(VotingTableName)
	VotingTableIDCol           = VotingTable.Col("id")
	VotingTableNameCol         = VotingTable.Col(nameColumn)
	VotingTableTextCol         = VotingTable.Col("text")
	VotingTableMultivariantCol = VotingTable.Col("multivariant")
	VotingTableBeginDateCol    = VotingTable.Col("begin_date")
	VotingTableEndDateCol      = VotingTable.Col("end_date")
)

type VotingRow struct {
	ID           int32          `db:"id"           goqu:"pk,skipinsert"`
	Name         string         `db:"name"`
	Text         sql.NullString `db:"text"`
	Multivariant bool           `db:"multivariant"`
	BeginDate    time.Time      `db:"begin_date"`
	EndDate      time.Time      `db:"end_date"`
}
