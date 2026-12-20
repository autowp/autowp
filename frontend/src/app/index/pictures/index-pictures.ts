import type {Picture} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, inject, linkedSignal} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {PictureFields, PictureListOptions, PicturesRequest, PictureStatus} from '@grpc/spec.pb';
import {PicturesClient} from '@grpc/spec.pbsc';
import {authenticatedParams, AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PicturesWebSocketService} from '@services/pictures-ws.service';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {Thumbnail} from 'app/thumbnail/thumbnail/thumbnail';
import {map, scan, startWith, throttleTime} from 'rxjs';

// Reload cadence for live "new picture accepted" notifications: the first accept in a
// burst reloads right away (leading edge), and if more accepts arrive within the window
// a single trailing reload catches them up, capping reloads to once per 15s.
const RELOAD_THROTTLE_MS = 15000;

@Component({
  selector: 'app-index-pictures',
  imports: [ResourceStatus, RouterLink, Thumbnail],
  templateUrl: './index-pictures.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class IndexPictures {
  readonly #picturesClient = inject(PicturesClient);
  readonly #languageService = inject(LanguageService);
  readonly #auth = inject(AuthService);
  readonly #picturesWs = inject(PicturesWebSocketService);

  readonly #revision = toSignal(
    this.#picturesWs.pictureAccepted$.pipe(
      startWith(void 0),
      throttleTime(RELOAD_THROTTLE_MS, undefined, {leading: true, trailing: true}),
      scan((revision) => revision + 1, 0),
    ),
    {requireSync: true},
  );

  protected readonly picturesResource = rxResource({
    id: 'index-pictures' + (this.#auth.authenticated() ? '-auth' : ''),
    params: () => authenticatedParams(this.#auth.authenticated(), {revision: this.#revision()}),
    stream: () =>
      this.#picturesClient
        .getPictures(
          new PicturesRequest({
            fields: new PictureFields({
              commentsCount: true,
              moderVote: true,
              nameHtml: true,
              nameText: true,
              thumbMedium: true,
              views: true,
              votes: true,
            }),
            language: this.#languageService.language,
            limit: 4,
            options: new PictureListOptions({
              acceptedInDays: 3,
              status: PictureStatus.PICTURE_STATUS_ACCEPTED,
            }),
            order: PicturesRequest.Order.ORDER_ACCEPT_DATETIME_DESC,
            paginator: false,
          }),
        )
        .pipe(map((response) => response.items ?? [])),
  });

  // Keep the last successful list through live refreshes within the same session.
  protected readonly items = linkedSignal({
    source: () => ({
      authenticated: this.#auth.authenticated(),
      pictures: this.picturesResource.hasValue() ? this.picturesResource.value() : undefined,
    }),
    computation: (current, previous): Picture[] | undefined =>
      current.pictures ?? (previous?.source.authenticated === current.authenticated ? previous?.value : undefined),
  });
}
