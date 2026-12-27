import type {Timezones} from '@grpc/spec.pb';

import {Service} from '@angular/core';

import {publicApiResource} from './public-api-resource';

@Service()
export class TimezoneService {
  public readonly timezones = publicApiResource<Timezones.AsProtobufJSON>(() => ({url: 'timezones'}));
}
