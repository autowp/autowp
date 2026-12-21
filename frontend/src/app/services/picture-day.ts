import type {Router} from '@angular/router';
import type {Inbox, Newbox} from '@grpc/spec.pb';

import {inject, untracked} from '@angular/core';
import {toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute} from '@angular/router';
import {formatGrpcDate} from '@services/utils';
import {map} from 'rxjs';

export function picturePage() {
  return toSignal(
    inject(ActivatedRoute).queryParamMap.pipe(
      map((params) => {
        const values = params.getAll('page');
        const value = values[0];
        if (values.length !== 1 || !value || !/^[1-9]\d{0,9}$/u.test(value)) return 1;
        const page = Number(value);
        return page <= 2_147_483_647 ? page : 1;
      }),
    ),
    {requireSync: true},
  );
}

type DayResult =
  | {authenticated: boolean; kind: 'new'; page: number; response: Newbox}
  | {brand: string; kind: 'inbox'; response: Inbox};

// Keep the resolved day only for the navigation that adds its date to the URL.
// NavigationExtras.info is transient and never stored in browser history.
export class PictureDayNavigation {
  constructor(private result: DayResult | undefined) {}

  static take(router: Router, date: string): DayResult | undefined {
    const navigation = untracked(() => router.currentNavigation() ?? router.lastSuccessfulNavigation());
    const info = navigation?.extras.info;
    if (!(info instanceof PictureDayNavigation)) return undefined;
    const result = info.result;
    info.result = undefined;
    const current = result?.response.currentDate;
    return current && formatGrpcDate(current) === date ? result : undefined;
  }
}
