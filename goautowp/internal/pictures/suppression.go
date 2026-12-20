package pictures

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/autowp/goautowp/internal/audit"
	"github.com/autowp/goautowp/internal/compliance"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

var ErrInvalidAuthor = errors.New("expected a named person")

type Suppression struct{ ID, Count int64 }

func (s *Repository) SuppressAuthor(ctx context.Context, id int64, opts compliance.CreateOptions) (Suppression, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Suppression{}, fmt.Errorf("begin author suppression: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	repo := transactionRepository(tx)

	names, err := repo.lockAuthor(ctx, tx, id)
	if err != nil {
		return Suppression{}, err
	}

	opts.Names = names

	objection, err := repo.complianceRepository.Create(ctx, opts)
	if err != nil {
		return Suppression{}, fmt.Errorf("record author objection: %w", err)
	}

	ids, err := unlinkAuthor(ctx, tx, id)
	if err != nil {
		return Suppression{}, err
	}

	if err := repo.DeleteAuthorSuggestionsByItem(ctx, id); err != nil {
		return Suppression{}, err
	}

	if err := repo.SetAuthorSuppression(ctx, ids, objection); err != nil {
		return Suppression{}, err
	}

	if err := enqueueCleanup(ctx, tx, objection, ids); err != nil {
		return Suppression{}, err
	}

	if err := audit.AddTx(ctx, tx, audit.Event{
		UserID: opts.AuthorUserID,
		Message: fmt.Sprintf(
			"GDPR: автор %q (%d вариант(а) написания) отвязан от %d фото и внесён в suppression list (реф. %q)",
			names[0],
			len(names),
			len(ids),
			opts.Reference,
		),
		Items:    []int64{id},
		Pictures: ids,
	}); err != nil {
		return Suppression{}, fmt.Errorf("audit author suppression: %w", err)
	}

	if err := items.DeletePersonItemTx(ctx, tx, id); err != nil {
		return Suppression{}, fmt.Errorf("delete suppressed author: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return Suppression{}, fmt.Errorf("commit author suppression: %w", err)
	}

	return Suppression{ID: objection, Count: int64(len(ids))}, nil
}

func (s *Repository) lockAuthor(ctx context.Context, tx *goqu.TxDatabase, id int64) ([]string, error) {
	var kind schema.ItemTableItemTypeID

	found, err := tx.Select(schema.ItemTableItemTypeIDCol).From(schema.ItemTable).
		Where(schema.ItemTableIDCol.Eq(id)).ForUpdate(goqu.Wait).ScanValContext(ctx, &kind)
	if err != nil {
		return nil, fmt.Errorf("lock author: %w", err)
	}

	if !found {
		return nil, items.ErrItemNotFound
	}

	if kind != schema.ItemTableItemTypeIDPerson {
		return nil, ErrInvalidAuthor
	}

	var names []string

	err = tx.Select(schema.ItemLanguageTableNameCol).From(schema.ItemLanguageTable).
		Where(schema.ItemLanguageTableItemIDCol.Eq(id), schema.ItemLanguageTableNameCol.IsNotNull()).
		Order(schema.ItemLanguageTableLanguageCol.Asc()).ForUpdate(goqu.Wait).ScanValsContext(ctx, &names)
	if err != nil {
		return nil, fmt.Errorf("lock author spellings: %w", err)
	}

	name, err := s.authorName(ctx, id)
	if err != nil {
		return nil, err
	}

	names = dedupeNames(append([]string{name}, names...))
	if len(names) == 0 {
		return nil, ErrInvalidAuthor
	}

	return names, nil
}

func (s *Repository) authorName(ctx context.Context, id int64) (string, error) {
	repo := items.NewRepository(s.db, 0, nil, s.textStorageRepository, nil)

	item, err := repo.Item(
		ctx,
		&query.ItemListOptions{ItemID: id, Language: audit.DefaultLanguage},
		&items.ItemFields{NameOnly: true},
	)
	if err != nil {
		return "", fmt.Errorf("load author name: %w", err)
	}

	return item.NameOnly, nil
}

func unlinkAuthor(ctx context.Context, tx *goqu.TxDatabase, id int64) ([]int64, error) {
	links := goqu.And(
		schema.PictureItemTableItemIDCol.Eq(id),
		schema.PictureItemTableTypeCol.Eq(schema.PictureItemTypeAuthor),
	)
	affected := tx.Select(schema.PictureItemTablePictureIDCol).From(schema.PictureItemTable).Where(links)

	_, err := tx.Select(schema.PictureTableIDCol).
		From(schema.PictureTable).
		Where(schema.PictureTableIDCol.In(affected)).
		Order(schema.PictureTableIDCol.Asc()).
		ForUpdate(goqu.Wait).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("lock credited pictures: %w", err)
	}

	var ids []int64

	err = tx.Delete(schema.PictureItemTable).Where(links).Returning(schema.PictureItemTablePictureIDCol).
		Executor().ScanValsContext(ctx, &ids)
	if err != nil {
		return nil, fmt.Errorf("unlink author: %w", err)
	}

	return ids, nil
}

// dedupeNames drops empty strings and case-insensitively duplicate names, keeping the first
// spelling seen.
func dedupeNames(names []string) []string {
	seen := make(map[string]struct{}, len(names))
	result := make([]string, 0, len(names))

	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}

		key := strings.ToLower(name)
		if _, ok := seen[key]; ok {
			continue
		}

		seen[key] = struct{}{}

		result = append(result, name)
	}

	return result
}
