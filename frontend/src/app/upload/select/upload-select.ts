import type {OnInit} from '@angular/core';

import {ChangeDetectionStrategy, Component, computed, effect, inject, linkedSignal} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, Router, RouterLink} from '@angular/router';
import {ItemFields, ItemListOptions, ItemsRequest, ItemType} from '@grpc/models';
import {ItemsApi} from '@services/items-api';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {perspectiveIDLogotype, perspectiveIDMixed} from '@services/picture';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber, validID} from '@utils/route-param';
import {isNotFoundError, notFoundError} from 'app/api-error';
import {of, switchMap, tap, timer} from 'rxjs';

import {chunk} from '../../chunk';
import {Paginator} from '../../paginator/paginator/paginator';
import {syncPage} from '../../paginator/sync-page';
import {UploadBrandSection} from './upload-brand-section';

@Component({
  selector: 'app-upload-select',
  imports: [RouterLink, Paginator, UploadBrandSection, ResourceStatus],
  templateUrl: './upload-select.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class UploadSelect implements OnInit {
  protected readonly route = inject(ActivatedRoute);
  readonly #router = inject(Router);
  readonly #notFound = inject(NotFoundService);
  readonly #pageEnv = inject(PageEnvService);

  readonly #itemsApi = inject(ItemsApi);
  readonly #languageService = inject(LanguageService);

  readonly #syncPage = syncPage();

  readonly #params = toSignal(this.route.queryParamMap, {requireSync: true});
  protected readonly brandId = computed(() => this.#params().get('brand_id'));
  protected readonly conceptsOpen = linkedSignal({source: this.brandId, computation: () => false});
  protected readonly brand = rxResource({
    params: () => this.brandId() ?? undefined,
    stream: ({params: id}) =>
      validID(id)
        ? this.#itemsApi
            .item({id, language: this.#languageService.language})
            .pipe(switchMap((item) => (item.itemTypeId === ItemType.ITEM_TYPE_BRAND ? of(item) : notFoundError())))
        : notFoundError(),
  });
  readonly #searchParams = computed(() =>
    this.brandId() === null
      ? {page: pageNumber(this.#params().getAll('page')), search: this.#params().get('search')?.trim() ?? ''}
      : undefined,
  );
  protected readonly brands = rxResource({
    params: this.#searchParams,
    stream: ({params}) => timer(50).pipe(switchMap(() => this.brandsObservable$(params.page, params.search))),
  });
  protected readonly groups = computed(() => chunk(this.brands.hasValue() ? this.brands.value().items : [], 6));
  protected readonly vehicles = ItemListOptions.create({isNotConcept: true, typeId: ItemType.ITEM_TYPE_VEHICLE});
  protected readonly engines = ItemListOptions.create({isNotConcept: true, typeId: ItemType.ITEM_TYPE_ENGINE});
  protected readonly concepts = ItemListOptions.create({isConcept: true});

  protected readonly perspectiveIDLogotype = perspectiveIDLogotype;
  protected readonly perspectiveIDMixed = perspectiveIDMixed;

  constructor() {
    effect(() => {
      if (isNotFoundError(this.brand.error())) this.#notFound.report();
    });
  }

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.UPLOAD_SELECT});
  }

  protected searchBrands(search: string): void {
    void this.#router.navigate([], {
      relativeTo: this.route,
      queryParamsHandling: 'merge',
      queryParams: {search: search || null, page: null},
      replaceUrl: true,
    });
  }

  private brandsObservable$(page: number, search: string) {
    const trimmed = search.trim();

    return this.#itemsApi
      .list(
        ItemsRequest.create({
          fields: ItemFields.create({
            nameOnly: true,
          }),
          language: this.#languageService.language,
          limit: 500,
          options: ItemListOptions.create({
            name: trimmed ? '%' + trimmed.replaceAll(/[\\%_]/gu, String.raw`\$&`) + '%' : undefined,
            typeId: ItemType.ITEM_TYPE_BRAND,
          }),
          order: ItemsRequest.Order.NAME,
          page,
        }),
      )
      .pipe(
        tap((response) => {
          this.#syncPage(page, response.paginator?.current);
        }),
      );
  }
}
