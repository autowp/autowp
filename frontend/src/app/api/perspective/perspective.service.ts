import type {PerspectivesItems} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {inject, Service} from '@angular/core';
import {Perspective} from '@grpc/spec.pb';
import {JsonApi} from '@services/json-api';
import {getPerspectiveTranslation} from '@utils/translations';
import {map, shareReplay} from 'rxjs';

@Service()
export class APIPerspectiveService {
  readonly #jsonApi = inject(JsonApi);

  readonly #perspectives$: Observable<Perspective[]> = this.#jsonApi
    .getPublic<PerspectivesItems.AsProtobufJSON>('pictures/perspectives')
    .pipe(
      map((response) => (response.items ?? []).map((item) => new Perspective(item))),
      shareReplay({bufferSize: 1, refCount: false}),
    );

  public readonly options$ = this.#perspectives$.pipe(
    map((perspectives) =>
      perspectives.map((perspective) => ({
        id: perspective.id,
        name: getPerspectiveTranslation(perspective.name),
      })),
    ),
    shareReplay({bufferSize: 1, refCount: false}),
  );

  public getPerspectives$(): Observable<Perspective[]> {
    return this.#perspectives$;
  }
}
