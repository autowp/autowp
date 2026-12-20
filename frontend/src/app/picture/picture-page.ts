import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {CommentsType} from '@grpc/spec.pb';
import {PicturesClient} from '@grpc/spec.pbsc';
import {AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PageId} from '@services/page-id';
import {errorMessage} from 'app/grpc';
import {bindPicturePage, picturePageRequest} from 'app/picture/picture-page-support';
import {map, of} from 'rxjs';

import {Comments} from '../comments/comments/comments';
import {PictureDetails} from './picture-details';
@Component({
  selector: 'app-picture-page',
  imports: [RouterLink, Comments, PictureDetails],
  templateUrl: './picture-page.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class PicturePage {
  readonly #route = inject(ActivatedRoute);
  readonly #picturesClient = inject(PicturesClient);
  readonly #languageService = inject(LanguageService);
  readonly #auth = inject(AuthService);

  readonly #identity = toSignal(this.#route.paramMap.pipe(map((route) => route.get('identity'))), {
    requireSync: true,
  });

  // Wait for a definite browser auth state before loading per-user data or reporting 404.
  // SSR is explicitly anonymous; pending browser initialization remains undefined.
  readonly #authenticated = this.#auth.authenticated;

  // The canonical-route redirect runs in pictureCanonicalGuard, so by the time this component is
  // constructed the URL is already the canonical one and the picture can be fetched straight off
  // the identity.
  // #authenticated is folded into id and params: the picture carries per-user fields (subscribed,
  // the caller's own vote, moder rights). A server-side render is anonymous; without this the
  // client would keep that anonymous snapshot after auth resolves. See CatalogueIndex.
  protected readonly pictureResource = rxResource({
    id: `picture-page-${this.#identity() ?? ''}${this.#authenticated() ? '-auth' : ''}`,
    params: () => {
      if (this.#authenticated() === undefined) return undefined;
      return {authenticated: !!this.#authenticated(), identity: this.#identity()};
    },
    stream: ({params: {identity}}) => {
      if (!identity) {
        return of(undefined);
      }

      return this.#picturesClient.getPicture(picturePageRequest(this.#languageService.language, identity));
    },
  });

  protected readonly CommentsType = CommentsType;

  protected readonly errorMessage = errorMessage;

  constructor() {
    bindPicturePage(this.pictureResource, () => PageId.PICTURE);
  }

  protected reloadPicture() {
    this.pictureResource.reload();
  }
}
