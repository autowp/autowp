import type {Spec, SpecsItems} from '@grpc/models';
import type {Observable} from 'rxjs';

import {inject, Service} from '@angular/core';
import {map, shareReplay} from 'rxjs';

import {JsonApi} from './json-api';

@Service()
export class SpecService {
  readonly #api = inject(JsonApi);

  public readonly specs$: Observable<Spec[]> = this.#api.getPublic<SpecsItems>('items/specs').pipe(
    map((response) => response.items),
    shareReplay({bufferSize: 1, refCount: false}),
  );
}
