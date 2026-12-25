import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, computed, effect, inject, input} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {CommentMessageFields, GetMessagesRequest} from '@grpc/spec.pb';
import {CommentsClient} from '@grpc/spec.pbsc';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {UserService} from '@services/user';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {isNotFoundError, notFoundError} from 'app/grpc';
import {map, of, switchMap} from 'rxjs';

import {Paginator} from '../../../paginator/paginator/paginator';

interface Order {
  apiValue: GetMessagesRequest.Order;
  name: string;
  value: string;
}

@Component({
  selector: 'app-users-user-comments',
  imports: [ResourceStatus, RouterLink, Paginator],
  templateUrl: './users-user-comments.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class UsersUserComments {
  readonly #userService = inject(UserService);
  readonly #route = inject(ActivatedRoute);
  readonly #notFound = inject(NotFoundService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #commentsClient = inject(CommentsClient);

  readonly page = input<number, RouteParam>(1, {transform: pageNumber});
  readonly order = input<string, RouteParam>('date_desc', {
    transform: (value) =>
      typeof value === 'string' && ['date_asc', 'vote_asc', 'vote_desc'].includes(value) ? value : 'date_desc',
  });
  readonly #identity = toSignal(this.#route.paramMap.pipe(map((params) => params.get('identity') ?? '')), {
    requireSync: true,
  });

  protected readonly userResource = rxResource({
    // Seeds status as resolved from TransferState on hydration, avoiding a loading-state blink.
    id: `users-user-comments-user-${this.#identity()}`,
    params: () => this.#identity(),
    stream: ({params: identity}) =>
      identity
        ? this.#userService
            .getByIdentity$(identity, undefined)
            .pipe(switchMap((user) => (user ? of(user) : notFoundError())))
        : notFoundError(),
  });

  // resource.value() throws while its resource is in an error state - hasValue() is the reactive
  // guard against that, so commentsResource's params() and the breadcrumb below don't blow up on
  // a non-NOT_FOUND userResource error (surfaced generically by the template instead).
  protected readonly userData = computed(() => (this.userResource.hasValue() ? this.userResource.value() : undefined));

  protected readonly commentsResource = rxResource({
    id: `users-user-comments-data-${this.#identity()}-${this.page()}-${this.order()}`,
    params: () => {
      const user = this.userData();

      return user ? {order: this.order(), page: this.page(), userId: user.id} : undefined;
    },
    stream: ({params: {order, page, userId}}) =>
      this.#commentsClient.getMessages(
        new GetMessagesRequest({
          excludeDeleted: true,
          fields: new CommentMessageFields({
            preview: true,
            route: true,
            vote: true,
          }),
          limit: 30,
          order: this.getOrderApiValue(order),
          page: page,
          userId,
        }),
      ),
  });

  protected readonly orders: Order[] = [
    {apiValue: GetMessagesRequest.Order.DATE_DESC, name: $localize`New`, value: 'date_desc'},
    {apiValue: GetMessagesRequest.Order.DATE_ASC, name: $localize`Old`, value: 'date_asc'},
    {apiValue: GetMessagesRequest.Order.VOTE_DESC, name: $localize`Positive`, value: 'vote_desc'},
    {apiValue: GetMessagesRequest.Order.VOTE_ASC, name: $localize`Negative`, value: 'vote_asc'},
  ];

  constructor() {
    effect(() => {
      if (isNotFoundError(this.userResource.error())) {
        this.#notFound.report();
        return;
      }

      this.order();
      this.page();
      this.userData();
      this.#pageEnv.set({pageId: PageId.USER_COMMENTS});
    });
  }

  protected getOrderApiValue(order: string): GetMessagesRequest.Order | undefined {
    const o = this.orders.find((o) => o.value === order);
    return o ? o.apiValue : undefined;
  }
}
