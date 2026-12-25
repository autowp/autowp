import type {OnInit} from '@angular/core';

import {ChangeDetectionStrategy, Component, inject, signal} from '@angular/core';
import {DeleteUserRequest} from '@grpc/spec.pb';
import {UsersClient} from '@grpc/spec.pbsc';
import {AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {UserService} from '@services/user';
import {browserWindow} from '@utils/browser-window';
import {hasGrpcStatus} from 'app/grpc';
import {StatusCode} from 'grpc-web-client/statuscode';
import Keycloak from 'keycloak-js';
import {RemarkModule} from 'ngx-remark';
import {firstValueFrom} from 'rxjs';

import {ToastsService} from '../../toasts/toasts.service';

@Component({
  selector: 'app-account-delete',
  imports: [RemarkModule],
  templateUrl: './account-delete.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AccountDelete implements OnInit {
  readonly #auth = inject(AuthService);
  readonly #profiles = inject(UserService);
  readonly #keycloak = inject(Keycloak);
  readonly #language = inject(LanguageService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #toastService = inject(ToastsService);
  readonly #usersGrpc = inject(UsersClient);
  readonly #window = browserWindow();
  protected readonly user = this.#auth.user;
  protected readonly pending = signal(false);
  // This flag selects the confirmation UI only. The API checks the signed login time.
  protected readonly confirmedUser = signal(
    this.#window ? new URL(this.#window.location.href).searchParams.get('confirm') : null,
  );

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.ACCOUNT_DELETE});
  }

  protected async signIn() {
    const user = this.user();
    if (!this.#window || !user || this.pending()) return;
    this.pending.set(true);
    const redirect = new URL(this.#window.location.href);
    redirect.searchParams.set('confirm', user.id);
    try {
      await this.#keycloak.login({
        prompt: 'login',
        maxAge: 0,
        locale: this.#language.language,
        redirectUri: redirect.href,
      });
    } catch (error: unknown) {
      this.#toastService.handleError(error);
      this.pending.set(false);
    }
  }

  protected async remove() {
    const user = this.user();
    if (!this.#window || !user || this.pending()) return;
    if (this.confirmedUser() !== user.id) return;
    this.pending.set(true);
    try {
      await firstValueFrom(this.#usersGrpc.deleteUser(new DeleteUserRequest({userId: user.id})));
    } catch (error: unknown) {
      if (hasGrpcStatus(error, StatusCode.FAILED_PRECONDITION)) this.confirmedUser.set(null);
      this.#toastService.handleError(error);
      this.pending.set(false);
      return;
    }

    this.#profiles.invalidate(user.id);
    const redirectUri = new URL('account/delete/deleted', this.#window.document.baseURI).href;
    try {
      await this.#keycloak.logout({redirectUri});
    } catch {
      void this.#keycloak.clearToken();
      this.#window.location.replace(redirectUri);
    }
  }
}
