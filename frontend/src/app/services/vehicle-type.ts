import type {VehicleType, VehicleTypeItems} from '@grpc/models';
import type {Observable} from 'rxjs';

import {inject, Service} from '@angular/core';
import {JsonApi} from '@services/json-api';
import {map, shareReplay} from 'rxjs';

@Service()
export class VehicleTypeService {
  readonly #jsonApi = inject(JsonApi);

  readonly #types$: Observable<VehicleType[]> = this.#jsonApi.get<VehicleTypeItems>('items/vehicle-types').pipe(
    map((data) => data.items),
    shareReplay({bufferSize: 1, refCount: false}),
  );

  readonly #typesPlain$ = this.#types$.pipe(
    map((types) => {
      const result: VehicleType[] = [];
      this.walkTypes(types, (type) => result.push(type));
      return result;
    }),
    shareReplay({bufferSize: 1, refCount: false}),
  );

  private walkTypes(types: VehicleType[], callback: (type: VehicleType) => void) {
    for (const type of types) {
      callback(type);
      this.walkTypes(type.childs, callback);
    }
  }

  public getTypes$(): Observable<VehicleType[]> {
    return this.#types$;
  }

  public getTypesPlain$(): Observable<VehicleType[]> {
    return this.#typesPlain$;
  }
}
