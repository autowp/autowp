import type {OnInit} from '@angular/core';
import type {Item, User} from '@grpc/spec.pb';
import type {NgbTypeaheadSelectItemEvent} from '@ng-bootstrap/ng-bootstrap';

import {AsyncPipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, DestroyRef, inject, signal} from '@angular/core';
import {rxResource, takeUntilDestroyed, toSignal} from '@angular/core/rxjs-interop';
import {form, FormField} from '@angular/forms/signals';
import {ActivatedRoute, Router, RouterLink} from '@angular/router';
import {
  CommentMessageFields,
  GetMessagesRequest,
  GetUserRequest,
  ItemFields,
  ItemRequest,
  ModeratorAttention,
  PictureStatus,
} from '@grpc/spec.pb';
import {CommentsClient, ItemsClient, UsersClient} from '@grpc/spec.pbsc';
import {NgbTypeahead} from '@ng-bootstrap/ng-bootstrap';
import {AuthService, Role} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {UserService} from '@services/user';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {createUserTypeahead} from 'app/users/user-typeahead';
import {catchError, distinctUntilChanged, EMPTY, map, of, switchMap, tap} from 'rxjs';

import {Paginator} from '../../paginator/paginator/paginator';
import {UserLink} from '../../user/user/user-link';
import {createItemTypeahead} from '../item-typeahead';

@Component({
  selector: 'app-moder-comments',
  imports: [ResourceStatus, RouterLink, NgbTypeahead, UserLink, Paginator, AsyncPipe, FormField],
  templateUrl: './moder-comments.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerComments implements OnInit {
  readonly #auth = inject(AuthService);
  readonly #userService = inject(UserService);
  readonly #destroyRef = inject(DestroyRef);
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #router = inject(Router);

  readonly #commentsClient = inject(CommentsClient);
  readonly #itemsClient = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);
  readonly #usersClient = inject(UsersClient);

  protected readonly moderatorAttention = form(signal(String(ModeratorAttention.NONE)));

  protected readonly itemID = signal<null | string>(null);
  protected readonly itemQuery = form(signal(''));
  protected readonly itemsDataSource = createItemTypeahead();

  protected readonly userQuery = form(signal(''));
  protected readonly usersDataSource = createUserTypeahead();

  protected readonly PictureStatus = PictureStatus;

  protected readonly userID$ = this.#route.queryParamMap.pipe(
    map((params) => params.get('user_id')),
    distinctUntilChanged(),
  );

  readonly #picturesOfItemID$ = this.#route.queryParamMap.pipe(
    map((params) => params.get('pictures_of_item_id')),
    distinctUntilChanged(),
  );

  readonly #moder = this.#auth.hasRole(Role.MODER);
  readonly #params = toSignal(this.#route.queryParamMap, {requireSync: true});
  protected readonly journal = rxResource({
    params: () =>
      this.#moder() ? {params: this.#params(), account: this.#auth.account(), roles: this.#auth.roles()} : undefined,
    stream: ({params: {params}}) => {
      const userID = params.get('user_id');
      const picturesOfItemID = params.get('pictures_of_item_id');
      const page = pageNumber(params.getAll('page'));
      const moderatorAttention =
        [ModeratorAttention.REQUIRED, ModeratorAttention.COMPLETE].find(
          (value) => String(value) === params.get('moderator_attention'),
        ) ?? ModeratorAttention.NONE;
      this.moderatorAttention().value.set(String(moderatorAttention));
      this.itemID.set(picturesOfItemID);

      return this.#commentsClient.getMessages(
        new GetMessagesRequest({
          fields: new CommentMessageFields({
            isNew: true,
            preview: true,
            route: true,
            status: true,
          }),
          limit: 30,
          moderatorAttention,
          order: GetMessagesRequest.Order.DATE_DESC,
          page,
          picturesOfItemId: picturesOfItemID ?? undefined,
          userId: userID ?? undefined,
        }),
      );
    },
  });
  protected readonly authors = rxResource({
    params: () =>
      this.journal.hasValue()
        ? this.journal
            .value()
            .items?.map((comment) => comment.authorId)
            .filter((id) => id !== '0')
        : undefined,
    stream: ({params}) => this.#userService.getUserMap$(params, {authenticated: true}),
  });
  protected readonly ModeratorAttention = ModeratorAttention;

  ngOnInit(): void {
    this.#pageEnv.set({
      layout: {isAdminPage: true},
      pageId: PageId.MODER_COMMENTS,
    });

    // Reflect the user_id / pictures_of_item_id query params back into the typeahead inputs on
    // load (and on back/forward), otherwise the field looks empty while the filter is active.
    this.userID$
      .pipe(
        tap((id) => {
          this.userQuery().value.set(id ? `#${id}` : '');
        }),
        switchMap((userID) =>
          userID
            ? this.#usersClient.getUser(new GetUserRequest({userId: userID})).pipe(catchError(() => EMPTY))
            : of(null),
        ),
        takeUntilDestroyed(this.#destroyRef),
      )
      .subscribe((user) => {
        this.userQuery().value.set(user ? this.userFormatter(user) : '');
      });

    this.#picturesOfItemID$
      .pipe(
        tap((id) => {
          this.itemQuery().value.set(id ? `#${id}` : '');
        }),
        switchMap((itemID) =>
          itemID
            ? this.#itemsClient
                .item(
                  new ItemRequest({
                    fields: new ItemFields({nameText: true}),
                    id: itemID,
                    language: this.#languageService.language,
                  }),
                )
                .pipe(catchError(() => EMPTY))
            : of(null),
        ),
        takeUntilDestroyed(this.#destroyRef),
      )
      .subscribe((item) => {
        this.itemQuery().value.set(item ? this.itemFormatter(item) : '');
      });
  }

  protected setModeratorAttention() {
    void this.#router.navigate([], {
      queryParams: {
        moderator_attention: this.moderatorAttention().value(),
        page: null,
      },
      queryParamsHandling: 'merge',
    });
  }

  // ngOnInit seeds these controls with a plain name string on a deep link, and NgbTypeahead also
  // runs inputFormatter over that string - so pass it straight through when it isn't an object.
  protected itemFormatter(x: Item | string) {
    return typeof x === 'string' ? x : x.nameText;
  }

  protected itemOnSelect(e: NgbTypeaheadSelectItemEvent): void {
    // e.item is typed `any` by ng-bootstrap - itemsDataSource above is the only source feeding
    // this typeahead, and it resolves Item[].
    const selected = e.item as Item;
    e.preventDefault();
    this.itemQuery().value.set(selected.nameText);
    void this.#router.navigate([], {
      queryParams: {
        page: null,
        pictures_of_item_id: selected.id,
      },
      queryParamsHandling: 'merge',
    });
  }

  protected clearItem(): void {
    this.itemQuery().value.set('');
    void this.#router.navigate([], {
      queryParams: {
        page: null,
        pictures_of_item_id: null,
      },
      queryParamsHandling: 'merge',
    });
  }

  protected userFormatter(x: string | User) {
    return typeof x === 'string' ? x : x.name;
  }

  protected userOnSelect(e: NgbTypeaheadSelectItemEvent): void {
    // e.item is typed `any` by ng-bootstrap - usersDataSource above is the only source feeding
    // this typeahead, and it resolves User[].
    const selected = e.item as User;
    e.preventDefault();
    this.userQuery().value.set(selected.name);
    void this.#router.navigate([], {
      queryParams: {
        page: null,
        user_id: selected.id,
      },
      queryParamsHandling: 'merge',
    });
  }

  protected clearUser(): void {
    this.userQuery().value.set('');
    void this.#router.navigate([], {
      queryParams: {
        page: null,
        user_id: null,
      },
      queryParamsHandling: 'merge',
    });
  }
}
