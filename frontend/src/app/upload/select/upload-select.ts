import type {OnInit} from '@angular/core';
import type {Item, ItemList, ItemParent, Pages} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {AsyncPipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, inject, signal} from '@angular/core';
import {ActivatedRoute, Router, RouterLink} from '@angular/router';
import {ItemFields, ItemListOptions, ItemRequest, ItemsRequest, ItemType} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {ItemChildren} from '@services/item-children';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {perspectiveIDLogotype, perspectiveIDMixed} from '@services/picture';
import {pageNumber, validID} from '@utils/route-param';
import {errorMessage, isNotFoundError} from 'app/grpc';
import {
  catchError,
  distinctUntilChanged,
  EMPTY,
  finalize,
  forkJoin,
  map,
  of,
  startWith,
  Subject,
  switchMap,
  tap,
  throwError,
  timer,
} from 'rxjs';

import {chunk} from '../../chunk';
import {Paginator} from '../../paginator/paginator/paginator';
import {syncPage} from '../../paginator/sync-page';
import {UploadSelectTreeItem} from './tree-item/upload-select-tree-item';

@Component({
  selector: 'app-upload-select',
  imports: [RouterLink, Paginator, UploadSelectTreeItem, AsyncPipe],
  templateUrl: './upload-select.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class UploadSelect implements OnInit {
  protected readonly route = inject(ActivatedRoute);
  readonly #router = inject(Router);
  readonly #notFound = inject(NotFoundService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #children = inject(ItemChildren);
  readonly #itemsClient = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);

  readonly #syncPage = syncPage();

  protected readonly loadError = signal<null | string>(null);
  protected readonly retry = new Subject<void>();
  protected readonly loading = signal(false);
  protected readonly conceptsOpen = signal(false);

  protected readonly data$: Observable<null | {
    brand:
      | undefined
      | {
          concepts: ItemParent[];
          engines: ItemParent[];
          item: Item;
          vehicles: ItemParent[];
        };
    brands: Item[][] | undefined;
    paginator: Pages | undefined;
  }> = this.route.queryParamMap.pipe(
    map((params) => ({
      brandId: params.get('brand_id'),
      page: pageNumber(params.getAll('page')),
      search: params.get('search')?.trim() ?? '',
    })),
    distinctUntilChanged((a, b) => JSON.stringify(a) === JSON.stringify(b)),
    switchMap((params) =>
      this.retry.pipe(
        startWith(undefined),
        switchMap(() => {
          this.loading.set(true);
          this.loadError.set(null);
          return forkJoin([
            params.brandId !== null ? this.brandObservable$(params.brandId) : of(undefined),
            params.brandId !== null
              ? of(undefined)
              : timer(50).pipe(switchMap(() => this.brandsObservable$(params.page, params.search))),
          ]).pipe(
            map(([brand, brands]) => ({
              brand,
              brands: chunk(brands?.items ?? [], 6),
              paginator: brands?.paginator,
            })),
            catchError((error: unknown) => {
              this.loadError.set(errorMessage(error));
              return of(null);
            }),
            finalize(() => {
              this.loading.set(false);
            }),
          );
        }),
      ),
    ),
  );

  protected readonly perspectiveIDLogotype = perspectiveIDLogotype;
  protected readonly perspectiveIDMixed = perspectiveIDMixed;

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

  private brandsObservable$(page: number, search: string): Observable<ItemList> {
    const trimmed = search.trim();

    return this.#itemsClient
      .list(
        new ItemsRequest({
          fields: new ItemFields({
            nameOnly: true,
          }),
          language: this.#languageService.language,
          limit: 500,
          options: new ItemListOptions({
            name: trimmed ? '%' + trimmed.replaceAll(/[\\%_]/gu, '\\$&') + '%' : undefined,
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

  private brandObservable$(brandId: string): Observable<{
    concepts: ItemParent[];
    engines: ItemParent[];
    item: Item;
    vehicles: ItemParent[];
  }> {
    if (!validID(brandId)) {
      this.#notFound.report();
      return EMPTY;
    }
    return this.#itemsClient.item(new ItemRequest({id: brandId, language: this.#languageService.language})).pipe(
      catchError((error: unknown) => {
        if (!isNotFoundError(error)) return throwError(() => error);
        this.#notFound.report();
        return EMPTY;
      }),
      switchMap((item) => {
        if (item.itemTypeId === ItemType.ITEM_TYPE_BRAND) return this.brandItemsObservable(item);
        this.#notFound.report();
        return EMPTY;
      }),
      map(([item, vehicles, engines, concepts]) => ({concepts, engines, item, vehicles})),
    );
  }

  private brandItemsObservable(item: Item) {
    return forkJoin([
      of(item),
      this.#children.list(item.id, new ItemListOptions({isNotConcept: true, typeId: ItemType.ITEM_TYPE_VEHICLE})),
      this.#children.list(item.id, new ItemListOptions({isNotConcept: true, typeId: ItemType.ITEM_TYPE_ENGINE})),
      this.#children.list(item.id, new ItemListOptions({isConcept: true})),
    ]);
  }
}
