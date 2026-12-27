import type {OnInit} from '@angular/core';

import {DatePipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, computed, effect, inject, linkedSignal} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {form, FormField} from '@angular/forms/signals';
import {ActivatedRoute, Router, RouterLink} from '@angular/router';
import {
  Inbox,
  ItemParentCacheListOptions,
  PictureFields,
  PictureItemListOptions,
  PictureListOptions,
  PicturesRequest,
  PictureStatus,
} from '@grpc/spec.pb';
import {PicturesClient} from '@grpc/spec.pbsc';
import {authenticatedParams, AuthService} from '@services/auth-service';
import {JsonApi} from '@services/json-api';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {PictureDayNavigation, picturePage} from '@services/picture-day';
import {formatGrpcDate, parseGrpcDate, parseStringToGrpcDate} from '@services/utils';
import {browserWindow} from '@utils/browser-window';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import Keycloak from 'keycloak-js';
import {map, of} from 'rxjs';

import {Paginator} from '../paginator/paginator/paginator';
import {Thumbnail} from '../thumbnail/thumbnail/thumbnail';

const ALL_BRANDS = 'all';

@Component({
  selector: 'app-inbox',
  imports: [ResourceStatus, RouterLink, FormField, Paginator, DatePipe, Thumbnail],
  templateUrl: './inbox-page.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class InboxPage implements OnInit {
  readonly #jsonApi = inject(JsonApi);
  readonly #router = inject(Router);
  readonly #auth = inject(AuthService);
  readonly #route = inject(ActivatedRoute);
  readonly #languageService = inject(LanguageService);
  readonly #keycloak = inject(Keycloak);
  readonly #pageEnv = inject(PageEnvService);
  readonly #picturesClient = inject(PicturesClient);
  readonly #window = browserWindow();

  readonly #params = toSignal(this.#route.paramMap, {requireSync: true});
  protected readonly brand = computed(() => this.#params().get('brand') ?? '');
  readonly #date = computed(() => this.#params().get('date') ?? '');
  readonly #page = picturePage();
  readonly #brandID = linkedSignal(() => (this.brand() === ALL_BRANDS ? '' : this.brand()));
  protected readonly inboxResource = rxResource({
    id: `inbox-${this.brand()}-${this.#date()}-${this.#auth.authenticated() ? 'auth' : 'anon'}`,
    params: () => {
      const brand = this.brand();
      return brand && this.#auth.authenticated() ? {brand, date: this.#date()} : undefined;
    },
    stream: ({params: {brand, date}}) => {
      const previous = PictureDayNavigation.take(this.#router, date);
      if (previous?.kind === 'inbox' && previous.brand === brand) return of(previous.response);
      const day = date ? parseStringToGrpcDate(date) : undefined;
      return this.#jsonApi
        .get<Inbox.AsProtobufJSON>('pictures/inbox', {
          brandId: brand === ALL_BRANDS ? undefined : brand,
          'date.year': day?.year,
          'date.month': day?.month,
          'date.day': day?.day,
          language: this.#languageService.language,
        })
        .pipe(
          map(
            (v) =>
              new Inbox({
                ...v,
                brands: v.brands ?? [],
                currentDate: v.currentDate ?? undefined,
                prevDate: v.prevDate ?? undefined,
                nextDate: v.nextDate ?? undefined,
              }),
          ),
        );
    },
  });

  protected readonly picturesResource = rxResource({
    id: `inbox-pictures-${this.brand()}-${this.#date()}-${this.#page()}-${this.#auth.authenticated() ? 'auth' : 'anon'}`,
    params: () => {
      const currentDate = this.inboxResource.hasValue() ? this.inboxResource.value().currentDate : undefined;
      if (!currentDate || formatGrpcDate(currentDate) !== this.#date()) return undefined;
      const brand = this.brand();
      return authenticatedParams(this.#auth.authenticated(), {
        currentDate,
        brandID: brand === ALL_BRANDS ? '' : brand,
        page: this.#page(),
      });
    },
    stream: ({params: {currentDate, brandID, page}}) =>
      this.#picturesClient.getPictures(
        new PicturesRequest({
          fields: new PictureFields({
            commentsCount: true,
            moderVote: true,
            nameHtml: true,
            nameText: true,
            thumbMedium: true,
            views: true,
            votes: true,
          }),
          language: this.#languageService.language,
          limit: 48,
          options: new PictureListOptions({
            createDate: currentDate,
            pictureItem: brandID
              ? new PictureItemListOptions({
                  itemParentCacheAncestor: new ItemParentCacheListOptions({parentId: brandID}),
                })
              : undefined,
            status: PictureStatus.PICTURE_STATUS_INBOX,
          }),
          order: PicturesRequest.Order.ORDER_CREATED_AT_DESC,
          page,
          paginator: true,
        }),
      ),
  });

  protected readonly brandID = form(this.#brandID);

  protected readonly formatGrpcDate = formatGrpcDate;
  protected readonly parseGrpcDate = parseGrpcDate;

  constructor() {
    effect(() => {
      if (this.#auth.authenticated() === false && this.#window) {
        void this.#keycloak.login({locale: this.#languageService.language, redirectUri: this.#window.location.href});
      }
    });
    effect(() => {
      if (!this.#auth.authenticated()) return;
      const brand = this.brand();
      if (!brand) {
        void this.#router.navigate(['/inbox', ALL_BRANDS], {replaceUrl: true, queryParamsHandling: 'preserve'});
        return;
      }
      if (!this.inboxResource.hasValue()) return;
      const response = this.inboxResource.value();
      const current = response.currentDate;
      if (current && formatGrpcDate(current) !== this.#date()) {
        void this.#router.navigate(['/inbox', brand, formatGrpcDate(current)], {
          replaceUrl: true,
          queryParamsHandling: 'preserve',
          info: new PictureDayNavigation({kind: 'inbox', brand, response}),
        });
      }
    });
  }

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.INBOX});
  }

  protected changeBrand() {
    void this.#router.navigate(['/inbox', this.#brandID() || 'all']);
  }
}
