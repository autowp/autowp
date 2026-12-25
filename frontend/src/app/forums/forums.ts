import type {Theme} from '@grpc/spec.pb';
import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, computed, effect, inject, input} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {GetThemeRequest, ListThemesRequest, ListTopicsRequest} from '@grpc/spec.pb';
import {ForumsClient} from '@grpc/spec.pbsc';
import {AuthService} from '@services/auth-service';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {getForumsThemeTranslation} from '@utils/translations';
import {isNotFoundError, notFoundError} from 'app/grpc';
import {combineLatest, map} from 'rxjs';

import {Paginator} from '../paginator/paginator/paginator';
import {forumUsers} from './forum-users';
import {forumId} from './move-themes';
import {ForumsThemeSummary} from './theme-summary/forums-theme-summary';
import {applyTopicChange, type TopicChange} from './topic-change';
import {ForumsTopicList} from './topic-list/forums-topic-list';

@Component({
  selector: 'app-forums',
  imports: [ResourceStatus, RouterLink, ForumsThemeSummary, ForumsTopicList, Paginator],
  templateUrl: './forums.html',
  styles: 'app-forums {display:block}',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Forums {
  readonly #notFound = inject(NotFoundService);
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #auth = inject(AuthService);
  readonly #grpc = inject(ForumsClient);

  readonly #session = computed(() => {
    const account = this.#auth.account();
    return account === undefined ? undefined : {account, roles: this.#auth.roles()};
  });
  readonly page = input<number, RouteParam>(1, {transform: pageNumber});

  readonly #themeID = toSignal(this.#route.paramMap.pipe(map((params) => params.get('theme_id'))), {
    requireSync: true,
  });

  protected readonly dataResource = rxResource({
    // Seeds status as resolved from TransferState on hydration, avoiding a loading-state blink.
    id: `forums-data-${this.#themeID() ?? ''}${this.#auth.account() ?? ''}-${this.#auth.roles()?.join('-') ?? ''}`,
    params: () => this.#session() && {session: this.#session(), themeID: this.#themeID()},
    stream: ({params: {themeID}}) => {
      if (themeID === null) {
        return this.#grpc
          .listThemes(new ListThemesRequest({includeSummary: true}))
          .pipe(map((response) => ({theme: null, themes: response.items ?? []})));
      }

      if (!forumId(themeID)) return notFoundError();
      return combineLatest([
        this.#grpc.getTheme(new GetThemeRequest({id: themeID})),
        this.#grpc.listThemes(new ListThemesRequest({includeSummary: true, themeId: themeID})),
      ]).pipe(map(([theme, themes]): {theme: null | Theme; themes: Theme[]} => ({theme, themes: themes.items ?? []})));
    },
  });

  // resource.value() throws while its resource is in an error state - hasValue() is the reactive
  // guard against that, so the effect below and the breadcrumb in the template don't blow up on a
  // non-NOT_FOUND dataResource error (surfaced generically by the template instead).
  protected readonly dataData = computed(() => (this.dataResource.hasValue() ? this.dataResource.value() : undefined));

  protected readonly topicsResource = rxResource({
    id: `forums-topics-${this.#route.snapshot.queryParamMap.get('page') ?? '1'}-${this.#themeID() ?? ''}${this.#auth.account() ?? ''}-${this.#auth.roles()?.join('-') ?? ''}`,
    params: () => {
      const theme = this.dataData()?.theme;
      if (!theme || theme.disableTopics) return undefined;
      return theme.id === this.#themeID()
        ? this.#session() && {session: this.#session(), page: this.page(), themeID: theme.id}
        : undefined;
    },
    stream: ({params: {page, themeID}}) =>
      this.#grpc.listTopics(new ListTopicsRequest({page, themeId: themeID, includeLastMessage: true})),
  });

  protected readonly authors = forumUsers(() => this.dataData()?.themes.map((theme) => theme.lastTopic) ?? []);

  constructor() {
    effect(() => {
      if (isNotFoundError(this.dataResource.error())) {
        this.#notFound.report();
        return;
      }
      const data = this.dataData();
      if (!data) {
        return;
      }

      if (data.theme) {
        this.#pageEnv.set({
          pageId: PageId.FORUM_THEME,
          title: getForumsThemeTranslation(data.theme.name),
        });
      } else {
        this.#pageEnv.set({pageId: PageId.FORUMS});
      }
    });
  }

  protected getForumsThemeTranslation(id: string): string {
    return getForumsThemeTranslation(id);
  }

  protected change(change: TopicChange) {
    const resource = this.topicsResource;
    if (!resource.hasValue()) return;
    const data = resource.value();
    const updated = applyTopicChange(data, change);
    if (updated === data) return;
    if (change.action === 'deleted') {
      this.dataResource.reload();
      return;
    }
    if (updated) resource.set(updated);
    else resource.reload();
  }
}
