import type {Article} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, effect, inject} from '@angular/core';
import {toSignal} from '@angular/core/rxjs-interop';
import {Meta} from '@angular/platform-browser';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {CommentsType} from '@grpc/spec.pb';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {publicApiResource} from '@services/public-api-resource';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {isNotFoundError} from 'app/api-error';
import {map} from 'rxjs';

import {Comments} from '../../comments/comments/comments';

@Component({
  selector: 'app-articles-article',
  imports: [RouterLink, Comments, ResourceStatus],
  templateUrl: './articles-article.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ArticlesArticle {
  readonly #notFound = inject(NotFoundService);
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #meta = inject(Meta);

  readonly #catname = toSignal(this.#route.paramMap.pipe(map((params) => params.get('catname'))), {
    requireSync: true,
  });

  protected readonly articleResource = publicApiResource<Article.AsProtobufJSON>(() => {
    const catname = this.#catname();
    return catname ? {url: 'articles/' + encodeURIComponent(catname)} : undefined;
  });

  protected readonly CommentsType = CommentsType;

  constructor() {
    effect(() => {
      if (!this.#catname() || isNotFoundError(this.articleResource.error())) {
        this.#notFound.report();
        return;
      }

      // resource.value() throws while its resource is in an error state - hasValue() is the
      // reactive guard against that, so a non-NOT_FOUND error (surfaced generically by the
      // template instead) doesn't blow up this effect.
      if (!this.articleResource.hasValue()) {
        return;
      }

      const article = this.articleResource.value();
      this.#pageEnv.set({
        pageId: PageId.ARTICLE,
        title: article.name,
      });
      this.#meta.updateTag({property: 'og:title', content: article.name});
    });
  }
}
