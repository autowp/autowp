import type {ContentLanguages} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {inject, Service} from '@angular/core';
import {JsonApi} from '@services/json-api';
import {map, shareReplay} from 'rxjs';

@Service()
export class ContentLanguageService {
  readonly #jsonApi = inject(JsonApi);

  public readonly languages$: Observable<string[]> = this.#jsonApi
    .getPublic<ContentLanguages.AsProtobufJSON>('catalogue/languages')
    .pipe(
      map((response) => response.languages),
      shareReplay({bufferSize: 1, refCount: false}),
    );
}
