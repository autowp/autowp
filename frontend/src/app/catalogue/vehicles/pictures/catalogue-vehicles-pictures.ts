import type {Item, ItemType, Pages, Picture} from '@grpc/models';
import type {RouteParam} from '@utils/route-param';
import type {Observable} from 'rxjs';

import {ChangeDetectionStrategy, Component, computed, effect, inject, input} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {
  ItemFields,
  ModeratorAttention,
  PictureFields,
  PictureListOptions,
  PicturesRequest,
  PictureStatus,
} from '@grpc/models';
import {authenticatedParams, AuthService, Role} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {PicturesApi} from '@services/pictures-api';
import {ItemHeading} from '@utils/item-header/item-heading';
import {pageNumber} from '@utils/route-param';
import {getItemTypeTranslation} from '@utils/translations';
import {errorMessage, isNotFoundError} from 'app/api-error';
import {vehicleLink, vehicleRoute} from 'app/catalogue/vehicles/vehicle-route';
import {itemContentPictures} from 'app/picture/picture-page-support';
import {map} from 'rxjs';

import type {CatalogueData} from '../../catalogue-service';

import {chunkBy} from '../../../chunk';
import {Paginator} from '../../../paginator/paginator/paginator';
import {Thumbnail} from '../../../thumbnail/thumbnail/thumbnail';
import {CatalogueService, convertChildsCounts} from '../../catalogue-service';
import {CatalogueItemMenu} from '../../item-menu/catalogue-item-menu';
import {VehicleBreadcrumbs} from '../vehicle-breadcrumbs';
@Component({
  selector: 'app-catalogue-vehicles-pictures',
  imports: [VehicleBreadcrumbs, RouterLink, ItemHeading, CatalogueItemMenu, Paginator, Thumbnail],
  templateUrl: './catalogue-vehicles-pictures.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CatalogueVehiclesPictures {
  readonly #pageEnv = inject(PageEnvService);
  readonly #route = inject(ActivatedRoute);
  readonly #catalogueService = inject(CatalogueService);
  readonly #auth = inject(AuthService);
  readonly #notFound = inject(NotFoundService);
  readonly #picturesApi = inject(PicturesApi);
  readonly #languageService = inject(LanguageService);
  protected readonly ModeratorAttention = ModeratorAttention;

  protected readonly canAcceptPicture = this.#auth.hasRole(Role.PICTURES_MODER);
  protected readonly canAddItem = this.#auth.hasRole(Role.CARS_MODER);
  protected readonly isModer = this.#auth.hasRole(Role.MODER);

  readonly #vehicleRoute = vehicleRoute(this.#route);

  readonly page = input<number, RouteParam>(1, {transform: pageNumber});

  readonly #exact = toSignal(this.#route.data.pipe(map((data) => !!data['exact'])), {requireSync: true});

  // Missing/unresolvable brand or path segments are surfaced by resolveCatalogue$ itself as a
  // NOT_FOUND resource error - see the constructor effect() below, which is the single place that
  // navigates off this resource's error() signal.
  //
  // `id` is suffixed with the brand/path/type route params read once at construction time - see
  // the identical note on CatalogueVehicles.catalogueResource in ../catalogue-vehicles.ts.
  protected readonly catalogueResource = rxResource({
    id: `catalogue-vehicles-pictures-catalogue-${this.#vehicleRoute.key()}${this.isModer() ? '-moder' : ''}`,
    params: () => ({isModer: !!this.isModer()}),
    stream: ({params: {isModer}}): Observable<CatalogueData> =>
      this.#catalogueService.resolveCatalogue$(
        this.#route,
        ItemFields.create({acceptedPicturesCount: true, childsCounts: true, design: true}),
        isModer,
      ),
  });

  // Reading a resource's value() while it's in an error state throws - every other computed()
  // and resource params() below that needs catalogueResource's data reads it through this signal
  // instead of the resource directly, so a real (non-NOT_FOUND) failure here degrades the rest of
  // the page to its "no data yet" branches instead of taking the whole component down. The error
  // itself is shown inline in the template (catalogue-vehicles-pictures.html), not swallowed here.
  protected readonly catalogueData = computed(() =>
    this.catalogueResource.hasValue() ? this.catalogueResource.value() : undefined,
  );

  protected readonly routerLink = computed(() => vehicleLink(this.catalogueData()));

  protected readonly picturesRouterLink = computed(() => {
    const routerLink = this.routerLink();
    return routerLink ? [...routerLink, ...(this.#exact() ? ['exact'] : []), 'pictures'] : undefined;
  });

  protected readonly item = computed<Item | undefined>(() => {
    const data = this.catalogueData();
    const item = data?.path.at(-1)?.item;
    return item ?? undefined;
  });

  // `id` includes `exact` on top of the brand/path/type route params: `.../pictures` and
  // `.../exact/pictures` are sibling route configs sharing this component (so switching between
  // them - e.g. via the "all pictures" link on the vehicle page - recreates the instance), and
  // `exact` materially changes the query below (itemId vs itemParentCacheAncestor). Without it the
  // new instance would seed from the other variant's TransferState entry and stick with it, since
  // params() never changes afterwards.
  protected readonly picturesResource = rxResource({
    id: `catalogue-vehicles-pictures-list-${this.#vehicleRoute.key()}-${this.#exact() ? 'exact' : ''}${this.#auth.authenticated() ? '-auth' : ''}`,
    params: () => {
      const item = this.item();
      return item
        ? authenticatedParams(this.#auth.authenticated(), {exact: this.#exact(), item, page: this.page()})
        : undefined;
    },
    stream: ({params: {exact, item, page}}): Observable<{paginator: null | Pages; pictures: Picture[][]}> =>
      this.#picturesApi
        .getPictures(
          PicturesRequest.create({
            fields: PictureFields.create({
              commentsCount: true,
              moderVote: true,
              nameHtml: true,
              nameText: true,
              thumbMedium: true,
              views: true,
              votes: true,
            }),
            language: this.#languageService.language,
            limit: 20,
            options: PictureListOptions.create({
              pictureItem: itemContentPictures(item.id, exact).pictureItem,
              status: PictureStatus.PICTURE_STATUS_ACCEPTED,
            }),
            order: PicturesRequest.Order.ORDER_PERSPECTIVES,
            page: page,
            paginator: true,
          }),
        )
        .pipe(
          map((response) => ({
            paginator: response.paginator,
            pictures: chunkBy(response.items, 4),
          })),
        ),
  });

  protected readonly convertChildsCounts = convertChildsCounts;
  protected readonly errorMessage = errorMessage;

  constructor() {
    effect(() => {
      if (isNotFoundError(this.catalogueResource.error())) {
        this.#notFound.report();
        return;
      }

      const item = this.item();
      if (!item) {
        return;
      }

      this.#pageEnv.set({
        pageId: PageId.PICTURES,
        title: $localize`All pictures of ${item.nameText}`,
      });
    });
  }

  protected getItemTypeTranslation(id: ItemType, type: string) {
    return getItemTypeTranslation(id, type);
  }
}
