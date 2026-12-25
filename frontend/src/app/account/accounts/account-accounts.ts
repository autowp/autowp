import type {OnInit} from '@angular/core';

import {ChangeDetectionStrategy, Component, computed, inject, signal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {AccountsAccount, DeleteUserAccountRequest} from '@grpc/spec.pb';
import {UsersClient} from '@grpc/spec.pbsc';
import {Empty} from '@ngx-grpc/well-known-types';
import {AuthService} from '@services/auth-service';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {finalize, map, tap} from 'rxjs';

import {ToastsService} from '../../toasts/toasts.service';
@Component({
  selector: 'app-account-accounts',
  imports: [ResourceStatus],
  templateUrl: './account-accounts.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AccountAccounts implements OnInit {
  readonly #auth = inject(AuthService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #toastService = inject(ToastsService);
  readonly #usersClient = inject(UsersClient);

  protected readonly accountsResource = rxResource({
    params: () => this.#auth.account() ?? undefined,
    stream: () =>
      this.#usersClient.getAccounts(new Empty()).pipe(
        tap({
          error: (error: unknown) => {
            this.#toastService.handleError(error);
          },
        }),
        map((response) => ({items: response.items ?? [], canRemoveLast: response.canRemoveLast})),
      ),
  });
  protected readonly accounts = computed(() =>
    this.accountsResource.hasValue() ? this.accountsResource.value().items : undefined,
  );

  protected readonly removing = signal(false);

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.ACCOUNT});
  }

  protected remove(account: AccountsAccount) {
    if (this.removing() || this.accountsResource.isLoading()) return;
    if (!this.accountsResource.hasValue()) return;
    const snapshot = this.accountsResource.value();
    this.removing.set(true);
    this.#usersClient
      .deleteUserAccount(new DeleteUserAccountRequest({id: account.id}))
      .pipe(
        finalize(() => {
          this.removing.set(false);
        }),
      )
      .subscribe({
        error: (response: unknown) => {
          this.#toastService.handleError(response);
        },
        next: () => {
          if (!this.accountsResource.hasValue() || this.accountsResource.value() !== snapshot) return;
          this.#toastService.success($localize`Account removed`);

          const items = snapshot.items.filter((item) => item.id !== account.id);
          this.accountsResource.set({
            ...snapshot,
            items: items.map(
              (item) =>
                new AccountsAccount({...item.toObject(), canRemove: snapshot.canRemoveLast || items.length > 1}),
            ),
          });
        },
      });
  }
}
