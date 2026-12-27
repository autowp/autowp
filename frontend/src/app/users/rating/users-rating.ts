import type {OnInit} from '@angular/core';
import type {GetUserRatingDetailsResponse, User, UsersRatingResponse} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {DecimalPipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, computed, inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {UserRatingKind} from '@grpc/spec.pb';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {publicApiResource} from '@services/public-api-resource';
import {UserService} from '@services/user';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {errorMessage} from 'app/api-error';
import {map, of} from 'rxjs';

import {UserLink} from '../../user/user/user-link';

enum Rating {
  COMMENT_LIKES = 'likes',
  PICTURE_LIKES = 'picture-likes',
  PICTURES = 'pictures',
  SPECS = 'specs',
}

// Only the top N rows expand into per-user brands/fans detail in the template.
const EXPANDED_ROWS_COUNT = 10;

const ratingEndpoints = {
  [Rating.COMMENT_LIKES]: {path: 'comments', kind: UserRatingKind.USER_RATING_KIND_COMMENT_LIKES},
  [Rating.PICTURE_LIKES]: {path: 'picture-likes', kind: UserRatingKind.USER_RATING_KIND_PICTURE_LIKES},
  [Rating.PICTURES]: {path: 'pictures', kind: UserRatingKind.USER_RATING_KIND_PICTURES},
  [Rating.SPECS]: {path: 'specifications', kind: UserRatingKind.USER_RATING_KIND_SPECS},
};

@Component({
  selector: 'app-users-rating',
  imports: [RouterLink, UserLink, DecimalPipe, ResourceStatus],
  templateUrl: './users-rating.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class UsersRating implements OnInit {
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #userService = inject(UserService);
  readonly #languageService = inject(LanguageService);

  protected readonly rating = toSignal(
    this.#route.paramMap.pipe(
      map((params) => {
        const rating = params.get('rating');
        switch (rating) {
          case Rating.COMMENT_LIKES:
          case Rating.PICTURE_LIKES:
          case Rating.PICTURES:
          case Rating.SPECS:
            return rating;
          default:
            return Rating.SPECS;
        }
      }),
    ),
    {requireSync: true},
  );

  protected readonly valueTitle = computed(() => {
    switch (this.rating()) {
      case Rating.COMMENT_LIKES:
        return $localize`Likes`;
      case Rating.PICTURE_LIKES:
        return $localize`Picture likes`;
      case Rating.PICTURES:
        return $localize`Pictures`;
      case Rating.SPECS:
        return $localize`Specs volume`;
    }
  });

  protected readonly usersResource = publicApiResource<UsersRatingResponse.AsProtobufJSON>(() => ({
    url: 'ratings/users/' + ratingEndpoints[this.rating()].path,
  }));

  protected readonly usersData = computed(() =>
    this.usersResource.hasValue() ? (this.usersResource.value().users ?? []) : undefined,
  );

  // Track the profile lookup as a resource so SSR waits for the names in the ranking.
  protected readonly usersByIdResource = rxResource({
    id: `users-rating-users-${this.rating()}`,
    params: () => this.usersData()?.map((row) => row.userId) ?? [],
    // A plain object rather than a Map: TransferState round-trips resource values through
    // JSON.stringify/JSON.parse for hydration, and Map instances serialize to '{}' (no own
    // enumerable properties, no toJSON), losing all entries.
    stream: ({params: userIds}): Observable<Record<string, User.AsProtobufJSON>> => {
      if (userIds.length === 0) {
        return of({});
      }
      return this.#userService.getUserMap$(userIds).pipe(map((userMap) => Object.fromEntries(userMap)));
    },
  });

  readonly #topUserIds = computed(
    () =>
      this.usersData()
        ?.slice(0, EXPANDED_ROWS_COUNT)
        .map((row) => row.userId) ?? [],
  );

  protected readonly detailsResource = publicApiResource<GetUserRatingDetailsResponse.AsProtobufJSON>(() => {
    const userIds = this.#topUserIds();
    return userIds.length
      ? {
          url: 'ratings/users/details',
          params: {
            kind: UserRatingKind[ratingEndpoints[this.rating()].kind],
            userIds,
            language: this.#languageService.language,
          },
        }
      : undefined;
  });
  protected readonly detailsByUser = computed(
    () =>
      new Map(
        this.detailsResource.hasValue()
          ? this.detailsResource.value().details?.map((detail) => [detail.userId, detail])
          : [],
      ),
  );

  protected readonly fansUsersResource = rxResource({
    id: `users-rating-fans-users-${this.rating()}`,
    params: () => {
      return [
        ...new Set(
          [...this.detailsByUser().values()].flatMap((detail) => (detail.fans ?? []).map((fan) => fan.userId)),
        ),
      ];
    },
    stream: ({params: userIds}): Observable<Record<string, User.AsProtobufJSON>> => {
      if (userIds.length === 0) {
        return of({});
      }
      return this.#userService.getUserMap$(userIds).pipe(map((userMap) => Object.fromEntries(userMap)));
    },
  });

  protected readonly Rating = Rating;
  protected readonly EXPANDED_ROWS_COUNT = EXPANDED_ROWS_COUNT;
  protected readonly errorMessage = errorMessage;

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.USERS_RATING});
  }
}
