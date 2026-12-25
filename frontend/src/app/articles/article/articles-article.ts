import {ChangeDetectionStrategy, Component, effect, inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {Meta} from '@angular/platform-browser';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {ArticleByCatnameRequest, CommentsType} from '@grpc/spec.pb';
import {ArticlesClient} from '@grpc/spec.pbsc';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {isNotFoundError, notFoundError} from 'app/grpc';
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
  readonly #articlesClient = inject(ArticlesClient);
  readonly #pageEnv = inject(PageEnvService);
  readonly #meta = inject(Meta);

  readonly #catname = toSignal(this.#route.paramMap.pipe(map((params) => params.get('catname'))), {
    requireSync: true,
  });

  protected readonly articleResource = rxResource({
    // Seeds status as resolved from TransferState on hydration, avoiding a loading-state blink.
    // Suffixed with the catname read once at construction time: a static id would let a second
    // instance of this component - created by navigating SSR /articles/foo -> away -> /articles/bar
    // before Angular's whenStable() ever resolves - match TransferState's still-present 'foo'
    // entry and seed itself with foo's article instead of fetching bar's.
    id: `articles-article-${this.#catname() ?? ''}`,
    params: () => this.#catname(),
    stream: ({params: catname}) => {
      if (!catname) {
        return notFoundError();
      }
      return this.#articlesClient.getItemByCatname(new ArticleByCatnameRequest({catname}));
    },
  });

  protected readonly CommentsType = CommentsType;

  constructor() {
    effect(() => {
      if (isNotFoundError(this.articleResource.error())) {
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
