import {ChangeDetectionStrategy, Component, effect, inject} from '@angular/core';
import {ActivatedRoute, Router} from '@angular/router';
import {AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {browserWindow} from '@utils/browser-window';
import Keycloak from 'keycloak-js';

import {loginReturnUrl, previousPage} from './return-url';

@Component({
  selector: 'app-login',
  standalone: true,
  template: '<ng-container i18n>Redirecting…</ng-container>',
  styleUrls: [],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Login {
  readonly #languageService = inject(LanguageService);
  readonly #keycloak = inject(Keycloak);
  readonly #auth = inject(AuthService);
  readonly #router = inject(Router);
  readonly #standalone = inject(ActivatedRoute).snapshot.routeConfig?.path === 'login';

  constructor() {
    const win = browserWindow();
    if (!win) return;
    const previous = this.#router.currentNavigation()?.previousNavigation?.finalUrl;
    const base = win.document.baseURI;
    const referrer = previous ? loginReturnUrl(base, this.#router.serializeUrl(previous)) : win.document.referrer;
    const target = this.#standalone ? previousPage(base, referrer) : win.location.href;
    effect(() => {
      const authenticated = this.#auth.authenticated();
      if (authenticated === false) {
        void this.#keycloak.login({locale: this.#languageService.language, redirectUri: target});
      } else if (authenticated && this.#standalone) {
        win.location.replace(target);
      }
    });
  }
}
