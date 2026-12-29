import type {IP} from '@grpc/models';
import type {Observable} from 'rxjs';

import {inject, Service} from '@angular/core';
import {map} from 'rxjs';

import {JsonApi} from './json-api';

@Service()
export class IpService {
  readonly #api = inject(JsonApi);

  readonly #hostnames = new Map<string, Observable<string>>();

  public getHostByAddr$(ip: string): Observable<string> {
    const hostname$ = this.#hostnames.get(ip);
    if (hostname$ !== undefined) {
      return hostname$;
    }

    const o$ = this.getIp$(ip, ['hostname']).pipe(map((response) => response.hostname));

    this.#hostnames.set(ip, o$);

    return o$;
  }

  public getIp$(ip: string, fields: string[]): Observable<IP> {
    return this.#api.get<IP>('traffic/ip', {ipAddress: ip || undefined, fields});
  }
}
