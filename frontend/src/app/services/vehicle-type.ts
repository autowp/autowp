import type {VehicleTypeItems} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {inject, Service} from '@angular/core';
import {VehicleType} from '@grpc/spec.pb';
import {JsonApi} from '@services/json-api';
import {map, shareReplay} from 'rxjs';

function vehicleType(value: VehicleType.AsProtobufJSON): VehicleType {
  return new VehicleType({...value, childs: value.childs?.map(vehicleType)});
}

@Service()
export class VehicleTypeService {
  readonly #jsonApi = inject(JsonApi);

  readonly #types$: Observable<VehicleType[]> = this.#jsonApi
    .get<VehicleTypeItems.AsProtobufJSON>('items/vehicle-types')
    .pipe(
      map((data) => (data.items ?? []).map(vehicleType)),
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
      this.walkTypes(type.childs ?? [], callback);
    }
  }

  public getTypes$(): Observable<VehicleType[]> {
    return this.#types$;
  }

  public getTypesPlain$(): Observable<VehicleType[]> {
    return this.#typesPlain$;
  }
}
