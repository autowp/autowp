import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute} from '@angular/router';
import {CommentsType} from '@grpc/spec.pb';
import {PicturesClient} from '@grpc/spec.pbsc';
import {AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PageId} from '@services/page-id';
import {requireRouteParent} from '@utils/require-route-parent';
import {errorMessage, notFoundError} from 'app/grpc';
import {bindPicturePage, itemContentPictures, picturePageRequest} from 'app/picture/picture-page-support';
import {map} from 'rxjs';

import {Comments} from '../../../../comments/comments/comments';
import {PictureDetails} from '../../../../picture/picture-details';
@Component({
  selector: 'app-twins-group-picture',
  imports: [Comments, PictureDetails],
  templateUrl: './twins-group-picture.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TwinsGroupPicture {
  readonly #route = inject(ActivatedRoute);
  readonly #picturesClient = inject(PicturesClient);
  readonly #languageService = inject(LanguageService);
  readonly #auth = inject(AuthService);

  // Wait for a definite browser auth state before loading per-user data or reporting 404.
  // SSR is explicitly anonymous; pending browser initialization remains undefined.
  readonly #authenticated = this.#auth.authenticated;

  protected readonly groupId = toSignal(
    requireRouteParent(requireRouteParent(this.#route)).paramMap.pipe(map((route) => route.get('group') ?? '')),
    {requireSync: true},
  );

  readonly #identity = toSignal(this.#route.paramMap.pipe(map((route) => route.get('identity'))), {
    requireSync: true,
  });

  protected readonly pictureResource = rxResource({
    // Seeds status as resolved from TransferState on hydration, avoiding a loading-state blink.
    id: `twins-group-picture-${this.groupId()}-${this.#identity() ?? ''}${this.#authenticated() ? '-auth' : ''}`,
    params: () => {
      if (this.#authenticated() === undefined) return undefined;
      return {authenticated: !!this.#authenticated(), groupId: this.groupId(), identity: this.#identity()};
    },
    stream: ({params: {groupId, identity}}) => {
      if (!identity) {
        return notFoundError();
      }

      return this.#picturesClient.getPicture(
        picturePageRequest(this.#languageService.language, identity, itemContentPictures(groupId)),
      );
    },
  });

  protected readonly CommentsType = CommentsType;

  protected readonly errorMessage = errorMessage;

  constructor() {
    bindPicturePage(this.pictureResource, () => PageId.TWINS_GROUP_PICTURES);
  }

  protected reloadPicture() {
    this.pictureResource.reload();
  }
}
