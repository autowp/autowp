import type {Router} from '@angular/router';
import type {Inbox, Newbox} from '@grpc/models';

import {inject, untracked} from '@angular/core';
import {toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute} from '@angular/router';
import {formatCalendarDate} from '@services/utils';
import {pageNumber} from '@utils/route-param';
import {map} from 'rxjs';

export function picturePage() {
  return toSignal(inject(ActivatedRoute).queryParamMap.pipe(map((params) => pageNumber(params.getAll('page')))), {
    requireSync: true,
  });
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
    return current && formatCalendarDate(current) === date ? result : undefined;
  }
}
