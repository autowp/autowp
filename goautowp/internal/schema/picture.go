package schema

import (
	"database/sql"
	"time"

	"github.com/doug-martin/goqu/v9"
)

type PictureStatus string

const (
	PictureStatusUnknown  PictureStatus = ""
	PictureStatusAccepted PictureStatus = "accepted"
	PictureStatusRemoving PictureStatus = "removing"
	PictureStatusRemoved  PictureStatus = "removed"
	PictureStatusInbox    PictureStatus = "inbox"

	PictureTableName                         = "picture"
	PictureTableIDColName                    = "id"
	PictureTableImageIDColName               = "image_id"
	PictureTableIdentityColName              = "identity"
	PictureTableIPColName                    = "ip"
	PictureTableOwnerIDColName               = "owner_id"
	PictureTableStatusColName                = "status"
	PictureTableChangeStatusUserIDColName    = "change_status_user_id"
	PictureTableWidthColName                 = "width"
	PictureTableHeightColName                = "height"
	PictureTableContentCountColName          = "content_count"
	PictureTableReplacePictureIDColName      = "replace_picture_id"
	PictureTableRequestIDColName             = "request_id"
	PictureTableWasReplacedColName           = "was_replaced"
	PictureTablePointColName                 = "point"
	PictureTableNameColName                  = "name"
	PictureTableTakenDayColName              = "taken_day"
	PictureTableTakenMonthColName            = "taken_month"
	PictureTableTakenYearColName             = "taken_year"
	PictureTableCopyrightsTextIDColName      = "copyrights_text_id"
	PictureTableAcceptDatetimeColName        = "accept_datetime"
	PictureTableRemovingDateColName          = "removing_date"
	PictureTableCreatedAtColName             = "created_at"
	PictureTableFilesizeColName              = "filesize"
	PictureTableDPIXColName                  = "dpi_x"
	PictureTableDPIYColName                  = "dpi_y"
	PictureTableLicenseIDColName             = "license_id"
	PictureTableSourceURLColName             = "source_url"
	PictureTableChangeSourceURLUserIDColName = "change_source_url_user_id"
	PictureTableChangeSourceURLDateColName   = "change_source_url_date"
	PictureTableAuthorSuppressionIDColName   = "author_suppression_id"

	PicturesTableIdentityLength = 6
)

var (
	PictureTable                         = goqu.T(PictureTableName)
	PictureTableIDCol                    = PictureTable.Col(PictureTableIDColName)
	PictureTableRequestIDCol             = PictureTable.Col(PictureTableRequestIDColName)
	PictureTableIdentityCol              = PictureTable.Col(PictureTableIdentityColName)
	PictureTableOwnerIDCol               = PictureTable.Col(PictureTableOwnerIDColName)
	PictureTableStatusCol                = PictureTable.Col(PictureTableStatusColName)
	PictureTableImageIDCol               = PictureTable.Col(PictureTableImageIDColName)
	PictureTableChangeStatusUserIDCol    = PictureTable.Col(PictureTableChangeStatusUserIDColName)
	PictureTableWidthCol                 = PictureTable.Col(PictureTableWidthColName)
	PictureTableHeightCol                = PictureTable.Col(PictureTableHeightColName)
	PictureTableReplacePictureIDCol      = PictureTable.Col(PictureTableReplacePictureIDColName)
	PictureTableWasReplacedCol           = PictureTable.Col(PictureTableWasReplacedColName)
	PictureTablePointCol                 = PictureTable.Col(PictureTablePointColName)
	PictureTableCopyrightsTextIDCol      = PictureTable.Col(PictureTableCopyrightsTextIDColName)
	PictureTableAcceptDatetimeCol        = PictureTable.Col(PictureTableAcceptDatetimeColName)
	PictureTableContentCountCol          = PictureTable.Col(PictureTableContentCountColName)
	PictureTableRemovingDateCol          = PictureTable.Col(PictureTableRemovingDateColName)
	PictureTableIPCol                    = PictureTable.Col(PictureTableIPColName)
	PictureTableCreatedAtCol             = PictureTable.Col(PictureTableCreatedAtColName)
	PictureTableLicenseIDCol             = PictureTable.Col(PictureTableLicenseIDColName)
	PictureTableSourceURLCol             = PictureTable.Col(PictureTableSourceURLColName)
	PictureTableChangeSourceURLUserIDCol = PictureTable.Col(
		PictureTableChangeSourceURLUserIDColName,
	)
	PictureTableChangeSourceURLDateCol = PictureTable.Col(PictureTableChangeSourceURLDateColName)
	PictureTableAuthorSuppressionIDCol = PictureTable.Col(PictureTableAuthorSuppressionIDColName)
)

type PictureRow struct {
	ID                    int64          `db:"id"                        goqu:"pk,skipinsert"`
	OwnerID               sql.NullInt64  `db:"owner_id"`
	ChangeStatusUserID    sql.NullInt64  `db:"change_status_user_id"`
	Identity              string         `db:"identity"`
	Status                PictureStatus  `db:"status"`
	ImageID               sql.NullInt64  `db:"image_id"`
	Width                 uint16         `db:"width"`
	Height                uint16         `db:"height"`
	Point                 NullPoint      `db:"point"`
	TakenYear             sql.NullInt16  `db:"taken_year"`
	TakenMonth            sql.NullByte   `db:"taken_month"`
	TakenDay              sql.NullByte   `db:"taken_day"`
	CopyrightsTextID      sql.NullInt32  `db:"copyrights_text_id"`
	AcceptDatetime        sql.NullTime   `db:"accept_datetime"`
	ReplacePictureID      sql.NullInt64  `db:"replace_picture_id"`
	WasReplaced           bool           `db:"was_replaced"`
	IP                    NullInet       `db:"ip"`
	Name                  sql.NullString `db:"name"`
	CreatedAt             time.Time      `db:"created_at"`
	DPIX                  sql.NullInt32  `db:"dpi_x"`
	DPIY                  sql.NullInt32  `db:"dpi_y"`
	LicenseID             PictureLicense `db:"license_id"`
	SourceURL             sql.NullString `db:"source_url"`
	ChangeSourceURLUserID sql.NullInt64  `db:"change_source_url_user_id"`
	ChangeSourceURLDate   sql.NullTime   `db:"change_source_url_date"`
	AuthorSuppressionID   sql.NullInt32  `db:"author_suppression_id"`
}
