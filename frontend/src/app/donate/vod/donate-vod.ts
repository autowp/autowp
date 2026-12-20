import type {OnInit} from '@angular/core';
import type {Item, User, VODDataResponse} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {AsyncPipe, formatDate} from '@angular/common';
import {ChangeDetectionStrategy, Component, inject, LOCALE_ID, signal} from '@angular/core';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {ItemFields, ItemRequest} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {browserWindow} from '@utils/browser-window';
import {timestampToDate} from '@utils/timestamp';
import {RemarkModule} from 'ngx-remark';
import {
  combineLatest,
  distinctUntilChanged,
  EMPTY,
  filter,
  firstValueFrom,
  forkJoin,
  map,
  merge,
  of,
  shareReplay,
  startWith,
  Subject,
  switchMap,
} from 'rxjs';

import {usdToRub} from '../../currencies';
import {ItemOfDayCard} from '../../item-of-day/item-of-day/item-of-day-card';
import {ToastsService} from '../../toasts/toasts.service';
import {DonateService} from '../donate.service';

const VOD_TIMEZONE = 'UTC';

@Component({
  selector: 'app-donate-vod',
  imports: [RouterLink, ItemOfDayCard, AsyncPipe, RemarkModule],
  templateUrl: './donate-vod.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DonateVod implements OnInit {
  readonly #route = inject(ActivatedRoute);
  protected readonly auth = inject(AuthService);
  readonly #donateService = inject(DonateService);
  readonly #pageEnv = inject(PageEnvService);
  protected readonly locale = inject(LOCALE_ID);
  readonly #languageService = inject(LanguageService);
  readonly #itemsClient = inject(ItemsClient);
  readonly #toastService = inject(ToastsService);
  readonly #window = browserWindow();

  readonly #user$ = this.auth.user$;

  protected readonly anonymous$ = combineLatest([
    this.#route.queryParamMap.pipe(
      map((params) => params.get('anonymous')),
      distinctUntilChanged(),
    ),
    this.auth.authenticated$,
  ]).pipe(
    map(([anonymous, authenticated]) => !authenticated || !!anonymous),
    shareReplay({bufferSize: 1, refCount: false}),
  );

  protected readonly date$ = this.#route.queryParamMap.pipe(
    map((params) => params.get('date')),
    map((date) => date ?? null),
    distinctUntilChanged(),
  );

  readonly #itemID$ = this.#route.queryParamMap.pipe(
    map((params) => Number.parseInt(params.get('item_id') ?? '', 10)),
    distinctUntilChanged(),
  );

  protected readonly itemSelected$ = this.#itemID$.pipe(map((itemID) => !!itemID));

  readonly #updatedItem = new Subject<Item>();
  protected readonly item$: Observable<Item | null> = this.#itemID$.pipe(
    switchMap((itemID) => {
      if (!Number.isSafeInteger(itemID) || itemID <= 0) {
        return of(null);
      }

      const id = itemID.toString();
      return merge(this.#loadItem(id), this.#updatedItem.pipe(filter((item) => item.id === id))).pipe(startWith(null));
    }),
    shareReplay({bufferSize: 1, refCount: true}),
  );

  protected readonly itemOfDayItem$: Observable<Item> = this.item$.pipe(switchMap((item) => (item ? of(item) : EMPTY)));

  protected readonly itemOfDayUser$: Observable<null | User> = this.anonymous$.pipe(
    switchMap((anonymous) => (anonymous ? of(null) : this.#user$)),
  );

  protected readonly userID$ = this.#user$.pipe(map((user) => (user ? user.id : null)));

  readonly #updatedCalendar = new Subject<VODDataResponse>();
  protected readonly checking = signal(false);
  protected readonly vod$ = merge(this.#donateService.getVOD$(), this.#updatedCalendar).pipe(
    shareReplay({bufferSize: 1, refCount: true}),
  );

  protected readonly dates$ = combineLatest([this.vod$, this.date$]).pipe(
    map(([vod, currentDate]) =>
      (vod.dates ?? []).map((d) => {
        const date = timestampToDate(d.date);
        const value = date ? formatDate(date, 'yyyy-MM-dd', this.locale, VOD_TIMEZONE) : null;
        return {
          active: value === currentDate,
          free: d.free,
          name: date ? formatDate(date, 'longDate', this.locale, VOD_TIMEZONE) : null,
          value,
        };
      }),
    ),
  );

  protected readonly formParams$ = combineLatest([
    this.anonymous$,
    this.date$,
    this.vod$,
    this.item$,
    this.userID$,
  ]).pipe(
    map(([anonymous, date, vod, item, userID]) => {
      if (
        !item?.isCompilesItemOfDay ||
        !date ||
        !this.#available(vod, date) ||
        (!anonymous && (!userID || userID === '0'))
      ) {
        return [];
      }

      const label = 'vod/' + date + '/' + item.id + '/' + (anonymous ? 0 : (userID ?? ''));

      return [
        {name: 'receiver', value: '41001161017513'},
        {name: 'sum', value: vod.sum.toString()},
        {name: 'need-email', value: 'false'},
        {name: 'need-fio', value: 'false'},
        {name: 'need-phone', value: 'false'},
        {name: 'need-address', value: 'false'},
        {name: 'formcomment', value: $localize`WheelsAge.org: vehicle of the day`},
        {name: 'short-dest', value: $localize`WheelsAge.org: vehicle of the day`},
        {name: 'label', value: label},
        {name: 'quickpay-form', value: 'donate'},
        {name: 'targets', value: $localize`Order ${label}`},
        {
          name: 'successURL',
          value: 'https://' + (this.#window?.location.host ?? '') + '/donate/vod/success',
        },
      ];
    }),
  );

  protected readonly usdToRub = usdToRub;

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.DONATE});
  }

  protected async submit(e: Event, date: null | string, item: Item | null): Promise<void> {
    e.preventDefault();
    const form = e.target;
    if (this.checking() || !(form instanceof HTMLFormElement) || !date || !item?.isCompilesItemOfDay) {
      return;
    }
    const original = new FormData(form);
    const label = original.get('label');
    if (!label) {
      return;
    }

    this.checking.set(true);
    try {
      const [current, vehicle] = await firstValueFrom(
        forkJoin([this.#donateService.getVOD$(), this.#loadItem(item.id)]),
      );
      this.#updatedItem.next(vehicle);
      this.#updatedCalendar.next(current);
      if (
        form.isConnected &&
        vehicle.id === item.id &&
        vehicle.isCompilesItemOfDay &&
        this.#available(current, date) &&
        original.get('sum') === current.sum.toString() &&
        new FormData(form).get('label') === label
      ) {
        form.submit();
      }
    } catch (error: unknown) {
      this.#toastService.handleError(error);
    } finally {
      this.checking.set(false);
    }
  }

  #loadItem(id: string): Observable<Item> {
    return this.#itemsClient.item(
      new ItemRequest({
        fields: new ItemFields({
          isCompilesItemOfDay: true,
          itemOfDayPictures: true,
          nameHtml: true,
        }),
        id,
        language: this.#languageService.language,
      }),
    );
  }

  #available(vod: VODDataResponse, value: string): boolean {
    return (vod.dates ?? []).some((d) => {
      const date = timestampToDate(d.date);
      return d.free && date && formatDate(date, 'yyyy-MM-dd', this.locale, VOD_TIMEZONE) === value;
    });
  }
}
