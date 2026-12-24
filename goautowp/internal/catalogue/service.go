package catalogue

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
)

var errDatabaseConnectionIsNil = errors.New("database connection is nil")

type Service struct {
	db   *goqu.Database
	pgDB *goqu.Database
}

func New(db, pgDB *goqu.Database) (*Service, error) {
	if db == nil {
		return nil, errDatabaseConnectionIsNil
	}

	if pgDB == nil {
		return nil, errDatabaseConnectionIsNil
	}

	return &Service{
		db:   db,
		pgDB: pgDB,
	}, nil
}

func (s *Service) VehicleTypesTree(
	ctx context.Context,
	parentID int64,
) ([]*pb.VehicleType, error) {
	var rows []struct {
		ID       int64         `db:"id"`
		Name     string        `db:"name"`
		ParentID sql.NullInt64 `db:"parent_id"`
	}

	err := s.pgDB.Select(
		schema.VehicleTypeTableIDCol, schema.VehicleTypeTableNameCol, schema.VehicleTypeTableParentIDCol,
	).
		From(schema.VehicleTypeTable).
		Order(schema.VehicleTypeTablePositionCol.Asc()).
		ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("catalogue.VehicleTypesTree: scan rows: %w", err)
	}

	nodes := make(map[int64]*pb.VehicleType, len(rows))
	for _, row := range rows {
		nodes[row.ID] = &pb.VehicleType{Id: row.ID, Name: row.Name, Childs: []*pb.VehicleType{}}
	}

	result := make([]*pb.VehicleType, 0)

	for _, row := range rows {
		node := nodes[row.ID]
		if row.ParentID.Valid {
			if parent := nodes[row.ParentID.Int64]; parent != nil {
				parent.Childs = append(parent.Childs, node)
			}
		}

		if (parentID == 0 && !row.ParentID.Valid) ||
			(parentID != 0 && row.ParentID.Valid && row.ParentID.Int64 == parentID) {
			result = append(result, node)
		}
	}

	return result, nil
}

func (s *Service) Specs(ctx context.Context, parentID int32) ([]*pb.Spec, error) {
	var rows []struct {
		ID        int32         `db:"id"`
		Name      string        `db:"name"`
		ShortName string        `db:"short_name"`
		ParentID  sql.NullInt32 `db:"parent_id"`
	}

	err := s.pgDB.Select(schema.SpecTableIDCol, schema.SpecTableNameCol,
		schema.SpecTableShortNameCol, schema.SpecTableParentIDCol).
		From(schema.SpecTable).
		Order(schema.SpecTableNameCol.Asc()).
		ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("catalogue.Specs: scan rows: %w", err)
	}

	nodes := make(map[int32]*pb.Spec, len(rows))
	for _, row := range rows {
		nodes[row.ID] = &pb.Spec{Id: row.ID, Name: row.Name, ShortName: row.ShortName, Childs: []*pb.Spec{}}
	}

	specs := make([]*pb.Spec, 0)

	for _, row := range rows {
		node := nodes[row.ID]
		if row.ParentID.Valid {
			if parent := nodes[row.ParentID.Int32]; parent != nil {
				parent.Childs = append(parent.Childs, node)
			}
		}

		if (parentID == 0 && !row.ParentID.Valid) ||
			(parentID != 0 && row.ParentID.Valid && row.ParentID.Int32 == parentID) {
			specs = append(specs, node)
		}
	}

	return specs, nil
}

func (s *Service) PerspectivePages(ctx context.Context) ([]*pb.PerspectivePage, error) {
	rows, err := s.pgDB.Select(schema.PerspectivePageTableIDCol, schema.PerspectivePageTableNameCol,
		schema.PerspectiveGroupTableIDCol, schema.PerspectiveGroupTableNameCol,
		schema.PerspectiveTableIDCol, schema.PerspectiveTableNameCol).
		From(schema.PerspectivePageTable).
		LeftJoin(schema.PerspectiveGroupTable, goqu.On(
			schema.PerspectivePageTableIDCol.Eq(schema.PerspectiveGroupTablePageIDCol),
		)).
		LeftJoin(schema.PerspectiveGroupPerspectiveTable, goqu.On(
			schema.PerspectiveGroupTableIDCol.Eq(schema.PerspectiveGroupPerspectiveTableGroupIDCol),
		)).
		LeftJoin(schema.PerspectiveTable, goqu.On(
			schema.PerspectiveTableIDCol.Eq(schema.PerspectiveGroupPerspectiveTablePerspectiveIDCol),
		)).
		Order(schema.PerspectivePageTableIDCol.Asc(), schema.PerspectiveGroupTablePositionCol.Asc(),
			schema.PerspectiveGroupTableIDCol.Asc(), schema.PerspectiveGroupPerspectiveTablePositionCol.Asc(),
			schema.PerspectiveTableIDCol.Asc(),
		).
		Executor().QueryContext(ctx) //nolint:sqlclosecheck // Deferred util.Close handles rows.
	if err != nil {
		return nil, fmt.Errorf("query perspective pages: %w", err)
	}
	defer util.Close(rows)

	pages := make([]*pb.PerspectivePage, 0)

	var (
		page  *pb.PerspectivePage
		group *pb.PerspectiveGroup
	)

	for rows.Next() {
		var (
			pageID                     int32
			pageName                   string
			groupID, perspectiveID     sql.NullInt32
			groupName, perspectiveName sql.NullString
		)
		if err := rows.Scan(&pageID, &pageName, &groupID, &groupName, &perspectiveID, &perspectiveName); err != nil {
			return nil, fmt.Errorf("scan perspective page: %w", err)
		}

		if page == nil || page.GetId() != pageID {
			page = &pb.PerspectivePage{Id: pageID, Name: pageName}
			pages = append(pages, page)
			group = nil
		}

		if !groupID.Valid {
			continue
		}

		if group == nil || group.GetId() != groupID.Int32 {
			group = &pb.PerspectiveGroup{Id: groupID.Int32, Name: groupName.String}
			page.Groups = append(page.Groups, group)
		}

		if perspectiveID.Valid {
			group.Perspectives = append(
				group.Perspectives,
				&pb.Perspective{Id: perspectiveID.Int32, Name: perspectiveName.String},
			)
		}
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate perspective pages: %w", err)
	}

	return pages, nil
}

func (s *Service) Perspectives(ctx context.Context) ([]*pb.Perspective, error) {
	sqSelect := s.pgDB.Select(schema.PerspectiveTableIDCol, schema.PerspectiveTableNameCol).
		From(schema.PerspectiveTable).
		Order(schema.PerspectiveTablePositionCol.Asc(), schema.PerspectiveTableIDCol.Asc())

	rows, err := sqSelect.Executor().QueryContext(ctx) //nolint:sqlclosecheck // Deferred util.Close handles rows.
	if err != nil {
		return nil, fmt.Errorf("catalogue.Perspectives: query rows: %w", err)
	}
	defer util.Close(rows)

	perspectives := make([]*pb.Perspective, 0)

	for rows.Next() {
		var perspective pb.Perspective

		err = rows.Scan(&perspective.Id, &perspective.Name)
		if err != nil {
			return nil, fmt.Errorf("catalogue.Perspectives: scan row: %w", err)
		}

		perspectives = append(perspectives, &perspective)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("catalogue.Perspectives: iterate rows: %w", err)
	}

	return perspectives, nil
}

func (s *Service) BrandVehicleTypes(
	ctx context.Context,
	brandID int32,
) ([]*pb.BrandVehicleType, error) {
	options := query.ItemListOptions{
		Dateful:                 true,
		TypeID:                  []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDVehicle},
		ItemParentCacheAncestor: &query.ItemParentCacheListOptions{ParentID: int64(brandID)},
	}

	sqSelect, err := options.Select(s.db, query.ItemAlias)
	if err != nil {
		return nil, fmt.Errorf("catalogue.BrandVehicleTypes: select vehicles: %w", err)
	}

	itemID := goqu.T(query.ItemAlias).Col(schema.ItemTableIDColName)
	sqSelect = sqSelect.Select(
		schema.VehicleTypeTableIDCol,
		schema.VehicleTypeTableNameCol,
		schema.VehicleTypeTableCatnameCol,
		goqu.COUNT(goqu.DISTINCT(itemID)),
	).Join(schema.ItemVehicleTypeTable, goqu.On(itemID.Eq(schema.ItemVehicleTypeTableItemIDCol))).
		Join(schema.VehicleTypeTable, goqu.On(
			schema.VehicleTypeTableIDCol.Eq(schema.ItemVehicleTypeTableVehicleTypeIDCol),
		)).
		GroupBy(schema.VehicleTypeTableIDCol).
		Order(schema.VehicleTypeTablePositionCol.Asc(), schema.VehicleTypeTableIDCol.Asc())

	rows, err := sqSelect.Executor().QueryContext(ctx) //nolint:sqlclosecheck // Deferred util.Close handles rows.
	if err != nil {
		return nil, fmt.Errorf("catalogue.BrandVehicleTypes: query rows: %w", err)
	}

	defer util.Close(rows)

	result := make([]*pb.BrandVehicleType, 0)

	for rows.Next() {
		var bvType pb.BrandVehicleType

		err = rows.Scan(&bvType.Id, &bvType.Name, &bvType.Catname, &bvType.ItemsCount)
		if err != nil {
			return nil, fmt.Errorf("catalogue.BrandVehicleTypes: scan row: %w", err)
		}

		result = append(result, &bvType)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("catalogue.BrandVehicleTypes: iterate rows: %w", err)
	}

	return result, nil
}
