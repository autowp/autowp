import type {User} from '@grpc/spec.pb';

import {DatePipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, computed, effect, inject, signal} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {FormField, submit} from '@angular/forms/signals';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {
  CommentMessageFields,
  CreateContactRequest,
  CreateTrafficBlacklistItemRequest,
  DeleteContactRequest,
  DeleteTrafficBlacklistItemRequest,
  DeleteUserPhotoRequest,
  DeleteUserRequest,
  GetMessagesRequest,
  GetUserAchievementsRequest,
  PictureFields,
  PictureListOptions,
  PicturesRequest,
  UserFields,
  UserPreferencesRequest,
  UserPreferencesResponse,
} from '@grpc/spec.pb';
import {
  AchievementsClient,
  CommentsClient,
  ContactsClient,
  PicturesClient,
  TrafficClient,
  UsersClient,
} from '@grpc/spec.pbsc';
import {NgbTooltip} from '@ng-bootstrap/ng-bootstrap';
import {AuthService, Role} from '@services/auth-service';
import {AppContactsService} from '@services/contacts';
import {IpService} from '@services/ip';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {UserService} from '@services/user';
import {browserWindow} from '@utils/browser-window';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {TimeAgoPipe} from '@utils/time-ago.pipe';
import {timestampToDate} from '@utils/timestamp';
import {getAchievementDescriptionTranslation, getAchievementTranslation} from '@utils/translations';
import {isNotFoundError, notFoundError} from 'app/grpc';
import {banPeriods, createBanForm} from 'app/users/ban-form';
import Keycloak from 'keycloak-js';
import {firstValueFrom, map, of, switchMap} from 'rxjs';

import {MessageDialogService} from '../../message-dialog/message-dialog.service';
import {SocialContactList} from '../../social-contacts/social-contact-list';
import {ToastsService} from '../../toasts/toasts.service';
import {UserLink} from '../../user/user/user-link';

@Component({
  selector: 'app-users-user',
  imports: [ResourceStatus, FormField, RouterLink, NgbTooltip, UserLink, DatePipe, TimeAgoPipe, SocialContactList],
  templateUrl: './users-user.html',
  styleUrl: './users-user.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class UsersUser {
  readonly #appContactsService = inject(AppContactsService);
  readonly #messageDialogService = inject(MessageDialogService);
  readonly #notFound = inject(NotFoundService);
  readonly #userService = inject(UserService);
  readonly #route = inject(ActivatedRoute);
  readonly #auth = inject(AuthService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #toastService = inject(ToastsService);
  readonly #ipService = inject(IpService);
  readonly #contactsClient = inject(ContactsClient);
  readonly #usersGrpc = inject(UsersClient);
  readonly #trafficClient = inject(TrafficClient);
  readonly #commentsClient = inject(CommentsClient);
  readonly #picturesClient = inject(PicturesClient);
  readonly #languageService = inject(LanguageService);
  readonly #achievementsClient = inject(AchievementsClient);
  readonly #keycloak = inject(Keycloak);
  readonly #window = browserWindow();

  protected readonly banPeriods = banPeriods;
  protected readonly banForm = createBanForm();
  protected readonly isAdmin = this.#auth.hasRole(Role.ADMIN);
  protected readonly canViewIp = this.#auth.hasRole(Role.MODER);
  protected readonly canBan = this.#auth.hasRole(Role.USERS_MODER);
  protected readonly isModer = this.#auth.hasRole(Role.MODER);

  protected readonly timestampToDate = timestampToDate;

  readonly #identity = toSignal(this.#route.paramMap.pipe(map((params) => params.get('identity') ?? '')), {
    requireSync: true,
  });

  readonly #authenticated = this.#auth.authenticated;

  protected readonly userResource = rxResource({
    // Seeds status as resolved from TransferState on hydration, avoiding a loading-state blink.
    // The `-auth` suffix - read once at construction, same reasoning as inContactsResource below -
    // keeps a signed-in visitor off the server's anonymous snapshot: this request asks for
    // moderator-only fields (lastIp), which SSR (always signed out) renders empty.
    id: `users-user-${this.#identity()}${this.#authenticated() ? '-auth' : ''}`,
    params: () =>
      this.#authenticated() === undefined
        ? undefined
        : {identity: this.#identity(), account: this.#auth.account(), roles: this.#auth.roles()},
    stream: ({params: {identity}}) =>
      this.#userService
        .getByIdentity$(
          identity,
          new UserFields({
            contacts: true,
            gravatarLarge: true,
            lastIp: true,
            lastOnline: true,
            photo: true,
            picturesAcceptedCount: true,
            picturesAdded: true,
            regDate: true,
          }),
        )
        .pipe(switchMap((user) => (user ? of(user) : notFoundError()))),
  });

  // resource.value() throws while its resource is in an error state - hasValue() is the reactive
  // guard against that, so the chained resources/computeds below don't blow up on a non-NOT_FOUND
  // userResource error (surfaced generically by the template instead).
  protected readonly userData = computed(() => (this.userResource.hasValue() ? this.userResource.value() : undefined));

  protected readonly picturesResource = rxResource({
    id: `users-user-pictures-${this.#identity()}`,
    params: () => this.userData()?.id,
    stream: ({params: userId}) =>
      this.#picturesClient
        .getPictures(
          new PicturesRequest({
            fields: new PictureFields({nameHtml: true}),
            language: this.#languageService.language,
            limit: 12,
            options: new PictureListOptions({ownerId: userId}),
            order: PicturesRequest.Order.ORDER_CREATED_AT_DESC,
            paginator: false,
          }),
        )
        .pipe(map((response) => response.items ?? [])),
  });

  protected readonly commentsResource = rxResource({
    id: `users-user-comments-${this.#identity()}`,
    params: () => {
      const user = this.userData();

      return user ? {deleted: user.deleted, userId: user.id} : undefined;
    },
    stream: ({params: {deleted, userId}}) => {
      if (deleted) {
        return of([]);
      }

      return this.#commentsClient
        .getMessages(
          new GetMessagesRequest({
            excludeDeleted: true,
            fields: new CommentMessageFields({
              preview: true,
              route: true,
            }),
            limit: 15,
            skipPaginator: true,
            order: GetMessagesRequest.Order.DATE_DESC,
            userId,
          }),
        )
        .pipe(map((response) => response.items ?? []));
    },
  });

  protected readonly achievementsResource = rxResource({
    id: `users-user-achievements-${this.#identity()}`,
    params: () => this.userData()?.id,
    stream: ({params: userId}) =>
      this.#achievementsClient
        .getUserAchievements(new GetUserAchievementsRequest({userId}))
        .pipe(map((response) => ({items: response.items ?? [], progress: response.progress ?? []}))),
  });

  readonly #currentUser = this.#auth.user;

  protected readonly authenticated = this.#auth.authenticated;

  protected readonly isNotMe = computed(() => {
    const user = this.userData();
    const currentUser = this.#currentUser();

    return !user || currentUser?.id !== user.id;
  });

  protected readonly ipResource = rxResource({
    id: `users-user-ip-${this.#identity()}`,
    params: () => this.userData()?.lastIp,
    stream: ({params: lastIp}) => {
      if (!lastIp) {
        return of(null);
      }

      return this.#ipService.getIp$(lastIp, ['blacklist', 'rights']);
    },
  });

  // `id` folds in #authenticated() as read once at construction - see the matching comment on
  // CatalogueIndex.brandResource for why: authenticated is always false during SSR, and
  // for an already-authenticated session it can already read true by the time this component
  // constructs (Keycloak resolving before bootstrap completes), which would otherwise let hydration
  // silently adopt the server's always-signed-out TransferState snapshot (of(false)) with no later
  // authenticated change left to trigger a refetch.
  protected readonly inContactsResource = rxResource({
    id: `users-user-in-contacts-${this.#identity()}${this.#authenticated() ? '-auth' : ''}`,
    params: () => {
      if (this.#authenticated() === undefined || (this.#authenticated() && this.#currentUser() === undefined))
        return undefined;
      const user = this.userData();

      return user && !user.deleted
        ? {
            account: this.#auth.account(),
            authenticated: this.#authenticated(),
            isNotMe: this.isNotMe(),
            userId: user.id,
          }
        : undefined;
    },
    stream: ({params: {authenticated, isNotMe, userId}}) => {
      if (!authenticated || !isNotMe) {
        return of(false);
      }

      return this.#appContactsService.isInContacts$(userId);
    },
  });

  // `id` folds in #authenticated() - same reasoning as inContactsResource above.
  protected readonly userPreferencesResource = rxResource({
    id: `users-user-preferences-${this.#identity()}${this.#authenticated() ? '-auth' : ''}`,
    params: () => {
      if (this.#authenticated() === undefined || (this.#authenticated() && this.#currentUser() === undefined))
        return undefined;
      const user = this.userData();

      return user && !user.deleted
        ? {
            account: this.#auth.account(),
            authenticated: this.#authenticated(),
            isNotMe: this.isNotMe(),
            userId: user.id,
          }
        : undefined;
    },
    stream: ({params: {authenticated, isNotMe, userId}}) => {
      if (!authenticated || !isNotMe) {
        return of(new UserPreferencesResponse());
      }

      return this.#usersGrpc.getUserPreferences(new UserPreferencesRequest({userId}));
    },
  });

  protected readonly inContactsData = computed(() =>
    this.inContactsResource.hasValue() ? this.inContactsResource.value() : undefined,
  );
  protected readonly disableCommentsNotificationsData = computed(() =>
    this.userPreferencesResource.hasValue()
      ? this.userPreferencesResource.value().disableCommentsNotifications
      : undefined,
  );
  protected readonly blacklistData = computed(() =>
    this.userPreferencesResource.hasValue() ? this.userPreferencesResource.value().blacklist : undefined,
  );
  // The viewed user has blacklisted the signed-in user: messaging them is not possible.
  protected readonly blockedByTargetData = computed(() =>
    this.userPreferencesResource.hasValue() ? this.userPreferencesResource.value().blockedByTarget : undefined,
  );

  protected readonly changingPreference = signal(false);
  protected readonly deleting = signal(false);

  constructor() {
    effect(() => {
      if (isNotFoundError(this.userResource.error())) {
        this.#notFound.report();
        return;
      }

      const user = this.userData();
      if (user) {
        this.#pageEnv.set({
          pageId: PageId.USER,
          title: user.name,
        });
      }
    });
  }

  protected openMessageForm(user: User) {
    if (this.authenticated()) {
      this.#messageDialogService.showDialog(user.id);
    } else if (this.#window) {
      void this.#keycloak.login({locale: this.#languageService.language, redirectUri: this.#window.location.href});
    }
  }

  protected setInContacts(user: User, value: boolean) {
    const call = value
      ? this.#contactsClient.createContact(new CreateContactRequest({contact: {contactUserId: user.id}}))
      : this.#contactsClient.deleteContact(new DeleteContactRequest({userId: user.id}));
    void this.changePreference(
      user,
      () => firstValueFrom(call),
      () => {
        this.inContactsResource.set(value);
      },
    );
  }

  protected setCommentNotificationsDisabled(user: User, value: boolean) {
    const req = new UserPreferencesRequest({userId: user.id});
    void this.changePreference(
      user,
      () =>
        firstValueFrom(
          value
            ? this.#usersGrpc.disableUserCommentsNotifications(req)
            : this.#usersGrpc.enableUserCommentsNotifications(req),
        ),
      () => {
        this.updatePreferences({disableCommentsNotifications: value});
      },
    );
  }

  protected setBlacklisted(user: User, value: boolean) {
    const req = new UserPreferencesRequest({userId: user.id});
    void this.changePreference(
      user,
      () =>
        firstValueFrom(value ? this.#usersGrpc.addUserToBlacklist(req) : this.#usersGrpc.removeUserFromBlacklist(req)),
      () => {
        this.updatePreferences({blacklist: value});
      },
    );
  }

  private updatePreferences(
    patch: Partial<Pick<UserPreferencesResponse, 'blacklist' | 'disableCommentsNotifications'>>,
  ) {
    if (this.userPreferencesResource.hasValue())
      this.userPreferencesResource.set(
        new UserPreferencesResponse({...this.userPreferencesResource.value().toObject(), ...patch}),
      );
  }

  private async changePreference(user: User, send: () => Promise<unknown>, apply: () => void) {
    if (this.changingPreference() || user !== this.userData()) return;
    const account = this.#auth.account();
    this.changingPreference.set(true);
    try {
      await send();
      if (account === this.#auth.account() && this.userData() === user) apply();
    } catch (error: unknown) {
      this.#toastService.handleError(error);
    } finally {
      this.changingPreference.set(false);
    }
  }

  protected async deletePhoto(user: User) {
    await this.deleteResource(user, true);
  }
  protected async deleteUser(user: User) {
    await this.deleteResource(user, false);
  }
  private async deleteResource(user: User, photo: boolean) {
    if (this.deleting() || this.userResource.isLoading() || !this.#window?.confirm($localize`Confirm deletion`)) return;
    this.deleting.set(true);
    try {
      const request = photo
        ? this.#usersGrpc.deleteUserPhoto(new DeleteUserPhotoRequest({id: user.id}))
        : this.#usersGrpc.deleteUser(new DeleteUserRequest({userId: user.id}));
      await firstValueFrom(request);
      this.#userService.invalidate(user.id);
      if (this.userData() === user) this.userResource.reload();
    } catch (error: unknown) {
      this.#toastService.handleError(error);
    } finally {
      this.deleting.set(false);
    }
  }

  protected removeFromBlacklist(ip: string) {
    this.#trafficClient.deleteTrafficBlacklistItem(new DeleteTrafficBlacklistItemRequest({ipAddress: ip})).subscribe({
      error: (response: unknown) => {
        this.#toastService.handleError(response);
      },
      next: () => {
        this.ipResource.reload();
      },
    });
  }

  protected addToBlacklist(ip: string) {
    void submit(this.banForm, async () => {
      try {
        await firstValueFrom(
          this.#trafficClient.createTrafficBlacklistItem(
            new CreateTrafficBlacklistItemRequest({
              item: {
                ipAddress: ip,
                period: Number(this.banForm().value().period),
                reason: this.banForm().value().reason,
              },
            }),
          ),
        );
        this.ipResource.reload();
      } catch (error: unknown) {
        this.#toastService.handleError(error);
      }
    });
  }

  protected getAchievementTranslation(code: string): string {
    return getAchievementTranslation(code);
  }

  protected getAchievementDescriptionTranslation(code: string): string {
    return getAchievementDescriptionTranslation(code);
  }
}
