import type {Perspective, PerspectivesItems} from '@grpc/models';
import type {Observable} from 'rxjs';

import {inject, Service} from '@angular/core';
import {JsonApi} from '@services/json-api';
import {getPerspectiveTranslation} from '@utils/translations';
import {map, shareReplay} from 'rxjs';

@Service()
export class APIPerspectiveService {
  readonly #jsonApi = inject(JsonApi);

  readonly #perspectives$: Observable<Perspective[]> = this.#jsonApi
    .getPublic<PerspectivesItems>('pictures/perspectives')
    .pipe(
      map((response) => response.items),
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
