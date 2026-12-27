import type {OnInit} from '@angular/core';
import type {Article, ArticlesResponse} from '@grpc/spec.pb';
import type {RouteParam} from '@utils/route-param';

import {DatePipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, computed, inject, input} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {NgbTooltip} from '@ng-bootstrap/ng-bootstrap';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {publicApiResource} from '@services/public-api-resource';
import {UserService} from '@services/user';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {TimeAgoPipe} from '@utils/time-ago.pipe';
import {map} from 'rxjs';

import {Paginator} from '../../paginator/paginator/paginator';
import {UserLink} from '../../user/user/user-link';

interface ArticleListItem {
  authorId: string;
  createdAt: null | string;
  description: string;
  id: string;
  name: string;
  previewUrl: string;
  routerLink: string[];
}

@Component({
  selector: 'app-articles-list',
  imports: [ResourceStatus, RouterLink, UserLink, NgbTooltip, Paginator, DatePipe, TimeAgoPipe],
  templateUrl: './article-list.html',
  styleUrl: './article-list.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ArticleList implements OnInit {
  readonly #pageEnv = inject(PageEnvService);
  readonly #userService = inject(UserService);

  readonly page = input<number, RouteParam>(1, {transform: pageNumber});

  protected readonly articlesResource = publicApiResource<ArticlesResponse.AsProtobufJSON>(() => ({
    url: 'articles',
    params: {page: this.page(), limit: 10},
  }));
  protected readonly articlesData = computed(() => {
    if (!this.articlesResource.hasValue()) return undefined;
    const response = this.articlesResource.value();
    return {
      articles: (response.items ?? []).map((article) => this.#mapArticle(article)),
      paginator: response.paginator,
    };
  });

  // A raw Observable + `| async` subscribed lazily from the template only starts once the
  // template first evaluates it, which can race Angular's SSR whenStable() check: the article
  // list's own resource reports its pending task done as soon as its HTTP response arrives, but
  // the change-detection pass that would evaluate `@for` and subscribe to each author's Observable
  // is scheduled separately and can land after SSR has already decided to serialize — so `<app-user>`
  // can end up missing from the SSR output. Chaining a second resource off articlesResource keeps
  // author lookups inside Angular's pending-task tracking the whole way through.
  protected readonly authorsResource = rxResource({
    id: 'articles-list-authors',
    params: () => this.articlesData()?.articles.map((article) => article.authorId) ?? [],
    // TransferState serializes profiles through JSON during hydration.
    stream: ({params}) =>
      this.#userService
        .getAuthorProfiles$(params)
        .pipe(map(({users, failed}) => ({users: Object.fromEntries(users), failed}))),
  });

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.ARTICLES});
  }

  #mapArticle(article: Article.AsProtobufJSON): ArticleListItem {
    return {
      authorId: article.authorId,
      createdAt: article.createTime,
      description: article.description,
      id: article.id,
      name: article.name,
      previewUrl: article.previewUrl,
      routerLink: ['/articles', article.catname],
    };
  }
}
