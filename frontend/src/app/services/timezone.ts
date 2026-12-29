import type {Timezones} from '@grpc/models';

import {Service} from '@angular/core';

import {publicApiResource} from './public-api-resource';

@Service()
export class TimezoneService {
  public readonly timezones = publicApiResource<Timezones>(() => ({url: 'timezones'}));
}
