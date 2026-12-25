package goautowp

import (
	"context"
	"errors"
	"fmt"

	"github.com/autowp/goautowp/internal/achievements"
	"github.com/autowp/goautowp/internal/comments"
	"github.com/autowp/goautowp/internal/forums"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/messaging"
	"github.com/autowp/goautowp/internal/telegram"
	"github.com/autowp/goautowp/internal/users"
)

type dailyTask struct {
	name string
	run  func(context.Context) error
}

func (s *Application) SchedulerDaily(ctx context.Context) error {
	container := s.container

	return runDailyTasks(
		ctx,
		dailyAction("UpdateSpecsVolumes", container.UsersRepository, (*users.Repository).UpdateSpecsVolumes),
		dailyAction("PurgeCommentSubmissions", container.CommentsRepository, (*comments.Repository).PurgeSubmissions),
		dailyCount("CleanupDeleted", container.CommentsRepository, (*comments.Repository).CleanupDeleted),
		dailyCount("PurgeDeletedTopics", container.Forums, (*forums.Repository).PurgeDeletedTopics),
		dailyAction("DeleteUnused", container.UsersRepository, (*users.Repository).DeleteUnused),
		dailyCount("AnonymizeOldContentIPs", container.UsersRepository, (*users.Repository).AnonymizeOldContentIPs),
		dailyCount("PurgeOldConsentLog", container.UsersRepository, (*users.Repository).PurgeOldConsentLog),
		dailyAction("PurgeSubmissions", container.MessagingRepository, (*messaging.Repository).PurgeSubmissions),
		dailyCount("Recycle", container.MessagingRepository, (*messaging.Repository).Recycle),
		dailyCount("RecycleSystem", container.MessagingRepository, (*messaging.Repository).RecycleSystem),
		dailyCount(
			"RecomputeTopPicturesContributors",
			container.AchievementsRepository,
			(*achievements.Repository).RecomputeTopPicturesContributors,
		),
		dailyCount(
			"RecomputeVeteranBadges",
			container.AchievementsRepository,
			(*achievements.Repository).RecomputeVeteranBadges,
		),
		dailyTask{"PurgeSubscriptionUpdates", func(ctx context.Context) error {
			db, err := container.GoquDB(ctx)
			if err != nil {
				return err
			}

			return telegram.PurgeSubscriptionUpdates(ctx, db)
		}},
	)
}

// Resolve each dependency inside its task so initialization failures stay local.
func dailyAction[T any](
	name string,
	get func(context.Context) (*T, error),
	run func(*T, context.Context) error,
) dailyTask {
	return dailyTask{name, func(ctx context.Context) error {
		repo, err := get(ctx)
		if err != nil {
			return err
		}

		return run(repo, ctx)
	}}
}

func dailyCount[T any, N int | int64](
	name string,
	get func(context.Context) (*T, error),
	run func(*T, context.Context) (N, error),
) dailyTask {
	return dailyAction(name, get, func(repo *T, ctx context.Context) error {
		affected, err := run(repo, ctx)
		if err != nil {
			return err
		}

		logging.Infof("%s: %d rows affected", name, affected)

		return nil
	})
}

func runDailyTasks(ctx context.Context, tasks ...dailyTask) error {
	var failures []error

	for _, task := range tasks {
		if err := ctx.Err(); err != nil {
			failures = append(failures, err)

			break
		}

		if err := task.run(ctx); err != nil {
			failures = append(failures, fmt.Errorf("goautowp.SchedulerDaily: %s: %w", task.name, err))
		}
	}

	return errors.Join(failures...)
}
