import type {OnInit} from '@angular/core';
import type {Item, User, VODDataResponse} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {AsyncPipe, formatDate} from '@angular/common';
import {HttpClient} from '@angular/common/http';
import {ChangeDetectionStrategy, Component, computed, inject, LOCALE_ID, signal} from '@angular/core';
import {rxResource, toObservable, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {ItemFields, ItemRequest} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {API_ORIGIN} from '@services/api-origin';
import {SKIP_AUTH_HEADER} from '@services/api.service';
import {AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {publicApiResource} from '@services/public-api-resource';
import {browserWindow} from '@utils/browser-window';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {RemarkModule} from 'ngx-remark';
import {combineLatest, distinctUntilChanged, firstValueFrom, forkJoin, map, of, shareReplay, switchMap} from 'rxjs';

import {usdToRub} from '../../currencies';
import {ItemOfDayCard} from '../../item-of-day/item-of-day/item-of-day-card';
import {ToastsService} from '../../toasts/toasts.service';
import {positiveParam} from './vod-params';

const CALENDAR_PATH = 'donations/vehicle-of-the-day';
const VOD_TIMEZONE = 'UTC';

@Component({
  selector: 'app-donate-vod',
  imports: [ResourceStatus, RouterLink, ItemOfDayCard, AsyncPipe, RemarkModule],
  templateUrl: './donate-vod.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DonateVod implements OnInit {
  readonly #route = inject(ActivatedRoute);
  protected readonly auth = inject(AuthService);
  readonly #http = inject(HttpClient);
  readonly #api = inject(API_ORIGIN);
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

  readonly #itemID = toSignal(this.#route.queryParamMap.pipe(map((params) => positiveParam(params, 'item_id'))));

  protected readonly itemResource = rxResource({
    id: 'donate-vod-item-' + (this.#itemID() ?? ''),
    params: () => this.#itemID(),
    stream: ({params}) => this.#loadItem(params),
  });
  protected readonly selectedItem = computed(() => (this.itemResource.hasValue() ? this.itemResource.value() : null));

  protected readonly itemOfDayUser$: Observable<null | User> = this.anonymous$.pipe(
    switchMap((anonymous) => (anonymous ? of(null) : this.#user$)),
  );

  protected readonly userID$ = this.#user$.pipe(map((user) => (user ? user.id : null)));

  protected readonly checking = signal(false);
  protected readonly calendarResource = publicApiResource<VODDataResponse.AsProtobufJSON>(() => ({url: CALENDAR_PATH}));
  protected readonly vod$ = toObservable(
    computed(() => (this.calendarResource.hasValue() ? this.calendarResource.value() : null)),
  );

  protected readonly dates$ = combineLatest([this.vod$, this.date$]).pipe(
    map(([vod, currentDate]) =>
      (vod?.dates ?? []).map((d) => {
        const date = d.date;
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
    toObservable(this.selectedItem),
    this.userID$,
  ]).pipe(
    map(([anonymous, date, vod, item, userID]) => {
      if (
        !item?.isCompilesItemOfDay ||
        !vod ||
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
    if (
      this.checking() ||
      !(form instanceof HTMLFormElement) ||
      !date ||
      !item?.isCompilesItemOfDay ||
      this.#itemID() !== item.id
    ) {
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
        forkJoin([
          this.#http.get<VODDataResponse.AsProtobufJSON>(this.#api + '/api/v3/' + CALENDAR_PATH, {
            cache: 'no-store',
            headers: {[SKIP_AUTH_HEADER]: '1'},
            transferCache: false,
          }),
          this.#loadItem(item.id),
        ]),
      );
      this.calendarResource.set(current);
      if (vehicle.id !== this.#itemID() || vehicle.id !== item.id) {
        return;
      }
      this.itemResource.set(vehicle);
      if (
        form.isConnected &&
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
          acceptedPicturesCount: true,
          isCompilesItemOfDay: true,
          itemOfDayPictures: true,
          nameHtml: true,
          route: true,
        }),
        id,
        language: this.#languageService.language,
      }),
    );
  }

  #available(vod: VODDataResponse.AsProtobufJSON, value: string): boolean {
    return (vod.dates ?? []).some((d) => {
      const date = d.date;
      return d.free && date && formatDate(date, 'yyyy-MM-dd', this.locale, VOD_TIMEZONE) === value;
    });
  }
}
