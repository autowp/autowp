import type {Language} from '@services/language';

import {DOCUMENT, isPlatformBrowser} from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  inject,
  PLATFORM_ID,
  Renderer2,
  signal,
} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {NavigationEnd, Router, RouterLink, RouterLinkActive, RouterOutlet} from '@angular/router';
import {environment} from '@environment/environment';
import {ItemFields, ItemListOptions, ItemsRequest, ItemType} from '@grpc/models';
import {
  NgbCollapse,
  NgbDropdown,
  NgbDropdownMenu,
  NgbDropdownToggle,
  NgbModal,
  NgbTooltip,
} from '@ng-bootstrap/ng-bootstrap';
import {AuthService} from '@services/auth-service';
import {ConsentService} from '@services/consent';
import {createPageTracker} from '@services/google-analytics';
import {ItemsApi} from '@services/items-api';
import {LanguageService} from '@services/language';
import {MessageService} from '@services/message';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {browserWindow} from '@utils/browser-window';
import {isPrerendering} from '@utils/is-prerendering';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import Keycloak from 'keycloak-js';
import {RemarkComponent} from 'ngx-remark';
import {filter, map, of} from 'rxjs';

import {CookieConsent} from './cookie-consent/cookie-consent';
import {ModerMenu} from './moder/menu/menu/moder-menu';
import {PageNotFound} from './page-not-found';
import {TermsGate} from './terms-gate/terms-gate';
import {ToastContainer} from './toasts/container/toast-container';
import {ToastsService} from './toasts/toasts.service';
import {UsersOnline} from './users/online/users-online';
@Component({
  selector: 'app-root',
  imports: [
    ModerMenu,
    RouterLink,
    NgbCollapse,
    RouterLinkActive,
    NgbDropdown,
    NgbDropdownToggle,
    NgbDropdownMenu,
    RouterOutlet,
    NgbTooltip,
    ToastContainer,
    ResourceStatus,
    RemarkComponent,
    PageNotFound,
    CookieConsent,
    TermsGate,
  ],
  templateUrl: './app.html',
  styleUrl: './app.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class App {
  readonly #auth = inject(AuthService);
  protected readonly router = inject(Router);
  protected readonly notFound = inject(NotFoundService);
  protected readonly consent = inject(ConsentService);
  readonly #isBrowser = isPlatformBrowser(inject(PLATFORM_ID));
  readonly #messageService = inject(MessageService);
  readonly #toastService = inject(ToastsService);
  protected readonly pageEnv = inject(PageEnvService);
  readonly #languageService = inject(LanguageService);
  readonly #modalService = inject(NgbModal);
  readonly #renderer = inject(Renderer2);
  readonly #keycloak = inject(Keycloak);
  readonly #itemsApi = inject(ItemsApi);
  readonly #document = inject(DOCUMENT);
  readonly #window = browserWindow();
  readonly #isPrerendering = isPrerendering();

  protected readonly languages: Language[] = environment.languages;
  protected readonly authenticated = this.#auth.authenticated;
  protected readonly newPersonalMessagesResource = this.#messageService.counts;
  protected readonly newPersonalMessages = computed(() =>
    this.newPersonalMessagesResource.hasValue() ? this.newPersonalMessagesResource.value().count : null,
  );
  protected readonly searchHostname: string;
  // Deterministic (not truly random) so the skeleton's widths match between the SSR pass and
  // client hydration - see IndexBrands.placeholderItems for the same reasoning.
  protected readonly categoriesPlaceholders = Array.from({length: 8}, (_, i) => ({width: 4 + (i % 5)}));

  // Stays false until the dropdown is opened for the first time - the categories list is only
  // ever needed once a visitor actually opens this menu, so fetching it unconditionally on every
  // page load (this component is the app shell) would be wasted work on the common path where
  // nobody opens it at all.
  protected readonly categoriesRequested = signal(false);

  protected readonly categoriesResource = rxResource({
    // Seeds status as resolved from TransferState on hydration, avoiding a loading-state blink.
    id: 'app-root-categories',
    params: () => (this.categoriesRequested() ? true : undefined),
    stream: () => {
      // Build-time prerendering has no backend to call (see isPrerendering()); skip straight to an
      // empty categories dropdown instead of failing the build with a transport error.
      if (this.#isPrerendering) {
        return of(null);
      }

      return this.#itemsApi.list(
        ItemsRequest.create({
          fields: ItemFields.create({
            descendantsCount: true,
            nameText: true,
          }),
          language: this.#languageService.language,
          limit: 20,
          skipPaginator: true,
          options: ItemListOptions.create({
            noParent: true,
            typeId: ItemType.ITEM_TYPE_CATEGORY,
          }),
        }),
        {anonymous: true},
      );
    },
  });

  protected readonly categoriesData = computed(() =>
    this.categoriesResource.hasValue() ? this.categoriesResource.value() : undefined,
  );

  protected readonly language: string = this.#languageService.language;
  protected readonly urlPath = toSignal(
    this.router.events.pipe(
      filter((event): event is NavigationEnd => event instanceof NavigationEnd),
      map((event) => event.urlAfterRedirects),
    ),
    {initialValue: this.router.navigated ? this.router.url : ''},
  );
  protected readonly languageLinks = computed(() => {
    const path = this.urlPath();
    return path ? this.languages.map((lang) => ({...lang, href: `//${lang.hostname}${path}`})) : null;
  });
  protected readonly isNavbarCollapsed = signal(true);

  // Rendered only in the browser: SSR has no localStorage, so the choice can't be known there and
  // showing the banner server-side would flash it for visitors who have already answered.
  protected readonly showConsentBanner = computed(() => this.#isBrowser && !this.consent.resolved());

  readonly #currentPath = computed(() => this.urlPath().split(/[?#]/u)[0] ?? '');
  readonly #termsGateExemptPaths = ['/tos', '/policy', '/rules'];
  // 'modal' blocks the page like before; on a page the gate itself links to, 'banner' drops the
  // backdrop so the linked page can actually be read, while still offering the same Accept
  // action - otherwise a same-tab navigation to one of those links would strand the user with no
  // way back to accepting.
  protected readonly termsGateMode = computed<'banner' | 'modal' | null>(() => {
    if (!this.#isBrowser || !this.authenticated()) return null;

    // Keycloak can restore the session before Me tells us whether this account needs the gate.
    if (!this.#auth.user()?.termsAcceptanceRequired && !this.#auth.userStatus.error()) return null;

    const path = this.#currentPath();
    if (!path) return null;
    return this.#termsGateExemptPaths.includes(path) ? 'banner' : 'modal';
  });

  constructor() {
    const win = this.#window;
    if (win && environment.production && environment.gaTrackingId) {
      const track = createPageTracker(environment.gaTrackingId, win, this.#document);
      effect(() => {
        track(this.consent.analyticsAllowed() ? this.urlPath() || null : null);
      });
    }

    effect(() => {
      const params = this.pageEnv.layoutParams();
      if (params.isGalleryPage) {
        this.#renderer.addClass(this.#document.body, 'gallery');
      } else {
        this.#renderer.removeClass(this.#document.body, 'gallery');
      }
    });

    let searchHostname = 'wheelsage.org';
    for (const itemLanguage of this.languages) {
      if (itemLanguage.code === this.language) {
        searchHostname = itemLanguage.hostname;
      }
    }

    this.searchHostname = searchHostname;
  }

  protected doLogin() {
    if (this.#window) {
      void this.#keycloak.login({
        locale: this.#languageService.language,
        redirectUri: this.#window.location.href,
      });
    }
  }

  protected signOut() {
    this.#auth.signOut$().subscribe({
      error: (error: unknown) => {
        this.#toastService.handleError(error);
      },
    });
  }

  protected showOnlineUsers() {
    this.#modalService.open(UsersOnline, {
      centered: true,
      size: 'lg',
    });
  }

  protected onCategoriesDropdownOpenChange(open: boolean): void {
    if (open) {
      if (this.categoriesResource.error()) this.categoriesResource.reload();
      else this.categoriesRequested.set(true);
    }
  }

  protected openCookieSettings(): void {
    this.consent.reopen();
  }
}
