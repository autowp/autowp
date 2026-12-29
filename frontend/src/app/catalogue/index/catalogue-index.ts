import type {BrandSections, Item, ItemLink} from '@grpc/models';
import type {Observable} from 'rxjs';

import {ChangeDetectionStrategy, Component, computed, effect, inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {Meta} from '@angular/platform-browser';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {
  ItemFields,
  ItemListOptions,
  ItemParentCacheListOptions,
  ItemsRequest,
  ItemType,
  ModeratorAttention,
  PictureFields,
  PictureItemFields,
  PictureItemListOptions,
  PictureItemsRequest,
  PictureListOptions,
  PicturesRequest,
  PictureStatus,
} from '@grpc/models';
import {NgbTooltip} from '@ng-bootstrap/ng-bootstrap';
import {AuthService, Role} from '@services/auth-service';
import {CatalogueDetailsApi} from '@services/catalogue-details-api';
import {ItemsApi} from '@services/items-api';
import {JsonApi} from '@services/json-api';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {PicturesApi} from '@services/pictures-api';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {getCatalogueSectionsTranslation} from '@utils/translations';
import {errorMessage, isNotFoundError, notFoundError} from 'app/api-error';
import {RemarkModule} from 'ngx-remark';
import {map, of, switchMap} from 'rxjs';

import {chunk} from '../../chunk';
import {CatalogueIndexPictures} from './pictures/catalogue-index-pictures';
// Keep in sync with ACCEPTED_IN_DAYS in ../recent/catalogue-recent.ts.
const RECENT_PICTURES_ACCEPTED_IN_DAYS = 365;

@Component({
  selector: 'app-catalogue-index',
  imports: [RouterLink, RemarkModule, CatalogueIndexPictures, NgbTooltip, ResourceStatus],
  templateUrl: './catalogue-index.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CatalogueIndex {
  readonly #jsonApi = inject(JsonApi);
  readonly #pageEnv = inject(PageEnvService);
  readonly #meta = inject(Meta);
  readonly #route = inject(ActivatedRoute);
  readonly #auth = inject(AuthService);
  readonly #notFound = inject(NotFoundService);
  readonly #details = inject(CatalogueDetailsApi);
  readonly #itemsApi = inject(ItemsApi);
  readonly #languageService = inject(LanguageService);
  readonly #picturesApi = inject(PicturesApi);
  protected readonly ModeratorAttention = ModeratorAttention;

  protected readonly ItemType = ItemType;

  protected readonly isModer = this.#auth.hasRole(Role.MODER);

  readonly #catname = toSignal(this.#route.paramMap.pipe(map((params) => params.get('brand'))), {
    requireSync: true,
  });

  // Chained resources (below) register their pending task through Angular's reactive graph
  // (an effect scheduled at construction) rather than lazy template `| async` subscription, so
  // they don't race Angular's SSR whenStable() check the way a raw Observable stored on an object
  // and subscribed later by the template would (see the Articles list author-lookup fix for the
  // full explanation). `id` also seeds each resource as already-resolved from TransferState on
  // hydration, avoiding a loading-state blink.
  //
  // Every `id` below is suffixed with the catname read once at construction time (component
  // construction happens per brand, since a route-param-only change reuses the instance and
  // never re-reads `id`). A static id would let a *second* CatalogueIndex instance -
  // created by navigating SSR /bmw -> away -> /toyota, all before Angular's whenStable() ever
  // resolves - match the TransferState entry BMW's SSR pass already wrote under the same static
  // key, and seed itself with BMW's data instead of fetching Toyota's.
  //
  // Missing catname / empty list response are both surfaced as a NOT_FOUND resource error rather
  // than an imperative Router.navigate() inside the stream — see the constructor effect() below,
  // which is the single place that reports not-found or toasts off this resource's
  // error()/value() signals.
  //
  // SSR renders anonymously. Separate moderator hydration data by identity of the request;
  // the shared role signal is synchronous when Keycloak has already initialized.
  protected readonly brandResource = rxResource({
    id: `catalogue-brand-${this.#catname() ?? ''}${this.isModer() ? '-moder' : ''}`,
    params: () => {
      if (this.isModer() === undefined) return undefined;
      return {catname: this.#catname(), isModer: this.isModer()};
    },
    stream: ({params: {catname, isModer}}): Observable<Item> => {
      if (!catname) {
        return notFoundError();
      }

      const fields = ItemFields.create({
        descendantTwinsGroupsCount: true,
        description: true,
        fullName: true,
        logo120: true,
        mostsActive: true,
        nameOnly: true,
        nameText: true,
      });
      // The backend rejects these two outright for a non-moderator caller
      // (items-grpc.go requestsModeratorOnlyFields), so they can't be requested unconditionally.
      if (isModer) {
        fields.inboxPicturesCount = true;
        fields.commentsAttentionsCount = true;
      }

      return this.#itemsApi
        .list(
          ItemsRequest.create({
            fields,
            language: this.#languageService.language,
            limit: 1,
            skipPaginator: true,
            options: ItemListOptions.create({
              catname,
              typeId: ItemType.ITEM_TYPE_BRAND,
            }),
          }),
        )
        .pipe(
          switchMap((response) => {
            const first = response.items[0];
            if (!first) {
              return notFoundError();
            }

            return of(first);
          }),
        );
    },
  });

  // resource.value() throws while its resource is in an error state - hasValue() is the reactive
  // guard against that, so the chained resources below don't blow up on a non-NOT_FOUND
  // brandResource error (surfaced generically by the template instead).
  protected readonly brandData = computed(() =>
    this.brandResource.hasValue() ? this.brandResource.value() : undefined,
  );

  // "New pictures" nav link only makes sense while such pictures (accepted within the last year)
  // actually exist - otherwise it's a dead end to an empty catalogue-recent.ts page. The count also
  // feeds the link's badge, so this fetches the paginator's totalItemCount rather than just a
  // boolean presence check.
  protected readonly recentPicturesCountResource = rxResource({
    id: `catalogue-brand-recent-pictures-count-${this.#catname() ?? ''}`,
    params: () => this.brandData(),
    stream: ({params: brand}) =>
      this.#picturesApi
        .getPictures(
          PicturesRequest.create({
            language: this.#languageService.language,
            limit: 1,
            options: PictureListOptions.create({
              acceptedInDays: RECENT_PICTURES_ACCEPTED_IN_DAYS,
              pictureItem: PictureItemListOptions.create({
                itemParentCacheAncestor: ItemParentCacheListOptions.create({parentId: brand.id}),
              }),
              status: PictureStatus.PICTURE_STATUS_ACCEPTED,
            }),
            paginator: true,
          }),
        )
        .pipe(map((response) => response.paginator?.totalItemCount ?? 0)),
  });

  protected readonly linksResource = rxResource({
    id: `catalogue-brand-links-${this.#catname() ?? ''}`,
    params: () => this.brandData(),
    stream: ({params: brand}) =>
      this.#details.links({itemId: brand.id}).pipe(
        map((response) => {
          const official: ItemLink[] = [];
          const club: ItemLink[] = [];
          const other: ItemLink[] = [];
          response.items.forEach((item) => {
            switch (item.type) {
              case 'club':
                club.push(item);
                break;
              case 'official':
                official.push(item);
                break;
              default:
                other.push(item);
                break;
            }
          });
          return {club, official, other};
        }),
      ),
  });

  protected readonly factoriesResource = rxResource({
    id: `catalogue-brand-factories-${this.#catname() ?? ''}`,
    params: () => this.brandData(),
    stream: ({params: brand}) =>
      this.#itemsApi
        .list(
          ItemsRequest.create({
            fields: ItemFields.create({
              nameHtml: true,
              nameText: true,
              pictureItems: PictureItemsRequest.create({
                fields: PictureItemFields.create({
                  picture: PicturesRequest.create({
                    fields: PictureFields.create({thumbMedium: true}),
                    options: PictureListOptions.create({status: PictureStatus.PICTURE_STATUS_ACCEPTED}),
                  }),
                }),
                limit: 1,
                options: PictureItemListOptions.create({
                  pictures: PictureListOptions.create({status: PictureStatus.PICTURE_STATUS_ACCEPTED}),
                }),
                order: PictureItemsRequest.Order.ORDER_LIKES,
              }),
            }),
            language: this.#languageService.language,
            limit: 4,
            options: ItemListOptions.create({
              descendant: ItemParentCacheListOptions.create({
                itemParentCacheAncestorByItemId: ItemParentCacheListOptions.create({
                  itemsByParentId: ItemListOptions.create({id: brand.id}),
                }),
              }),
              pictureItems: PictureItemListOptions.create({
                pictures: PictureListOptions.create({
                  status: PictureStatus.PICTURE_STATUS_ACCEPTED,
                }),
              }),
              typeId: ItemType.ITEM_TYPE_FACTORY,
            }),
          }),
        )
        .pipe(map((response) => response.items.map((item) => ({item, picture: item.pictureItems?.items[0]?.picture})))),
  });

  protected readonly sectionsResource = rxResource({
    id: `catalogue-brand-sections-${this.#catname() ?? ''}`,
    params: () => this.brandData(),
    stream: ({params: brand}) =>
      this.#jsonApi
        .getPublic<BrandSections>(`brands/${encodeURIComponent(brand.id)}/sections`, {
          language: this.#languageService.language,
        })
        .pipe(
          map((response) =>
            response.sections.map((section) => ({
              halfChunks: chunk(section.groups, 2).map((halfChunk) => chunk(halfChunk, 2)),
              name: getCatalogueSectionsTranslation(section.name),
              routerLink: section.routerLink,
            })),
          ),
        ),
  });

  protected readonly errorMessage = errorMessage;

  constructor() {
    // NOT_FOUND is reported to NotFoundService (App renders <app-page-not-found> in place
    // of the outlet) rather than via Router.navigate(['/error-404']): SSR doesn't honour an
    // imperative navigation fired mid-render - whenStable() can serialize a blank outlet before it
    // registers. Non-NOT_FOUND errors aren't toasted here - the template already renders
    // `errorMessage(brandResource.error())` inline, so a toast would just duplicate it.
    effect(() => {
      if (isNotFoundError(this.brandResource.error())) {
        this.#notFound.report();
        return;
      }

      // resource.value() throws while its resource is in an error state - hasValue() is the
      // reactive guard against that.
      if (!this.brandResource.hasValue()) {
        return;
      }

      const brand = this.brandResource.value();
      this.#meta.updateTag({property: 'og:title', content: brand.nameText});
      if (brand.logo120) {
        this.#meta.updateTag({property: 'og:image', content: brand.logo120.src});
      }

      this.#pageEnv.set({
        pageId: PageId.CATALOGUE_INDEX,
        title: brand.nameText,
      });
    });
  }
}
