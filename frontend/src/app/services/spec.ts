import type {Spec, SpecsItems} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {inject, Service} from '@angular/core';
import {map, shareReplay} from 'rxjs';

import {JsonApi} from './json-api';

@Service()
export class SpecService {
  readonly #api = inject(JsonApi);

  public readonly specs$: Observable<Spec.AsProtobufJSON[]> = this.#api
    .getPublic<SpecsItems.AsProtobufJSON>('items/specs')
    .pipe(
      map((response) => response.items ?? []),
      shareReplay({bufferSize: 1, refCount: false}),
    );
}
