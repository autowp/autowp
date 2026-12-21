import type {NgbTypeaheadSelectItemEvent} from '@ng-bootstrap/ng-bootstrap';
import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, computed, effect, inject, input, signal, untracked} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {form, FormField} from '@angular/forms/signals';
import {Router, RouterLink} from '@angular/router';
import {AttrUserValuesFields, AttrUserValuesRequest, User} from '@grpc/spec.pb';
import {AttrsClient} from '@grpc/spec.pbsc';
import {NgbTypeahead} from '@ng-bootstrap/ng-bootstrap';
import {AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {UserService} from '@services/user';
import {errorMessage} from 'app/grpc';
import {createUserTypeahead} from 'app/users/user-typeahead';
import {catchError, map, of} from 'rxjs';

import {Login} from '../../login/login';
import {CarsAttrsChangeLogItemCacheService} from './item-cache.service';
import {CarsAttrsChangeLogRow} from './row/cars-attrs-change-log-row';

@Component({
  selector: 'app-cars-attrs-change-log',
  imports: [Login, RouterLink, NgbTypeahead, FormField, CarsAttrsChangeLogRow],
  templateUrl: './cars-attrs-change-log.html',
  styleUrl: './cars-attrs-change-log.scss',
  providers: [CarsAttrsChangeLogItemCacheService],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CarsAttrsChangeLog {
  readonly #router = inject(Router);
  readonly #pageEnv = inject(PageEnvService);

  readonly #userService = inject(UserService);
  readonly #attrsClient = inject(AttrsClient);
  readonly #languageService = inject(LanguageService);

  protected readonly authenticated = inject(AuthService).authenticated;

  readonly userId = input('', {
    // eslint-disable-next-line @angular-eslint/no-input-rename -- Preserve the public query parameter name.
    alias: 'user_id',
    transform: (value: RouteParam) => (Array.isArray(value) ? value[0] : value) ?? '',
  });

  readonly itemId = input('', {
    // eslint-disable-next-line @angular-eslint/no-input-rename -- Preserve the public query parameter name.
    alias: 'item_id',
    transform: (value: RouteParam) => (Array.isArray(value) ? value[0] : value) ?? '',
  });

  protected readonly itemsResource = rxResource({
    params: () => (this.authenticated() ? {itemID: this.itemId(), userID: this.userId()} : undefined),
    stream: ({params: {itemID, userID}}) =>
      this.#attrsClient
        .getUserValues(
          new AttrUserValuesRequest({
            fields: new AttrUserValuesFields({valueText: true}),
            itemId: itemID,
            language: this.#languageService.language,
            userId: userID || undefined,
          }),
        )
        .pipe(map((response) => response.items ?? [])),
  });

  readonly #control = form(signal(''));
  #selectedUser: null | User = null;

  protected readonly usersDataSource = createUserTypeahead((id) => this.#userService.getUser$(id));

  protected readonly userQuery = this.#control;
  protected readonly hasUserID = computed(() => !!this.userId());

  protected readonly errorMessage = errorMessage;

  constructor() {
    this.#pageEnv.set({pageId: PageId.SPECS_ADMIN});

    effect((onCleanup) => {
      const id = this.userId();
      const authenticated = this.authenticated();
      const selected = this.#selectedUser;
      const fallback = id ? '#' + id : '';
      this.#control().value.set(selected?.id === id ? selected.name : fallback);
      if (!id || !authenticated || selected?.id === id) return;

      const subscription = this.#userService
        .getUser$(id)
        .pipe(catchError(() => of(null)))
        .subscribe((user) => {
          if (user && this.userId() === id && untracked(this.#control().value) === fallback) {
            this.#control().value.set(user.name);
          }
        });
      onCleanup(() => {
        subscription.unsubscribe();
      });
    });
  }

  protected userFormatter(x: string | User) {
    return x instanceof User ? x.name : x;
  }

  protected userOnSelect(e: NgbTypeaheadSelectItemEvent): void {
    // e.item is typed `any` by ng-bootstrap - usersDataSource above is the only source feeding
    // this typeahead, and it resolves User[].
    const selected = e.item as null | User;
    e.preventDefault();
    this.#selectedUser = selected;
    this.#control().value.set(selected?.name ?? '');
    void this.#router.navigate([], {
      queryParams: {
        user_id: selected?.id,
      },
      queryParamsHandling: 'merge',
    });
  }

  protected clearUser(): void {
    this.#selectedUser = null;
    this.#control().value.set('');
    void this.#router.navigate([], {
      queryParams: {
        user_id: null,
      },
      queryParamsHandling: 'merge',
    });
  }
}
