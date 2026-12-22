import type {OnInit} from '@angular/core';

import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {RouterLink} from '@angular/router';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {browserWindow} from '@utils/browser-window';
import Keycloak from 'keycloak-js';

@Component({
  selector: 'app-account-access',
  imports: [RouterLink],
  templateUrl: './account-access.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AccountAccess implements OnInit {
  readonly #pageEnv = inject(PageEnvService);

  readonly #keycloak = inject(Keycloak);
  readonly #language = inject(LanguageService);
  readonly #window = browserWindow();

  protected changePassword() {
    if (!this.#window) return;
    void this.#keycloak.login({
      action: 'UPDATE_PASSWORD',
      locale: this.#language.language,
      redirectUri: this.#window.location.href,
    });
  }

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.ACCOUNT_ACCESS});
  }
}
