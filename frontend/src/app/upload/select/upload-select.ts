import type {OnInit} from '@angular/core';
import type {Item, ItemList, ItemParent, Pages} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {AsyncPipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, inject, signal} from '@angular/core';
import {toObservable} from '@angular/core/rxjs-interop';
import {form, FormField} from '@angular/forms/signals';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {ItemFields, ItemListOptions, ItemRequest, ItemsRequest, ItemType} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {ItemChildren} from '@services/item-children';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {perspectiveIDLogotype, perspectiveIDMixed} from '@services/picture';
import {pageNumber} from '@utils/route-param';
import {errorMessage, isNotFoundError} from 'app/grpc';
import {
  catchError,
  combineLatest,
  debounceTime,
  distinctUntilChanged,
  EMPTY,
  finalize,
  forkJoin,
  map,
  of,
  startWith,
  Subject,
  switchMap,
  throwError,
} from 'rxjs';

import {chunk} from '../../chunk';
import {Paginator} from '../../paginator/paginator/paginator';
import {UploadSelectTreeItem} from './tree-item/upload-select-tree-item';

@Component({
  selector: 'app-upload-select',
  imports: [FormField, RouterLink, Paginator, UploadSelectTreeItem, AsyncPipe],
  templateUrl: './upload-select.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class UploadSelect implements OnInit {
  readonly #route = inject(ActivatedRoute);
  readonly #notFound = inject(NotFoundService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #children = inject(ItemChildren);
  readonly #itemsClient = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);

  protected readonly loadError = signal<null | string>(null);
  protected readonly retry = new Subject<void>();
  readonly #search = signal('');
  protected readonly search = form(this.#search);
  readonly #search$ = toObservable(this.#search);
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
  }> = combineLatest([
    this.#search$.pipe(
      startWith(''),
      map((value) => value.trim()),
      distinctUntilChanged(),
      debounceTime(50),
    ),
    this.#route.queryParamMap.pipe(
      map((params) => ({
        brandId: params.get('brand_id'),
        page: pageNumber(params.getAll('page')),
      })),
    ),
  ]).pipe(
    map(([search, query]) => ({brandId: query.brandId, page: query.page, search})),
    distinctUntilChanged((a, b) => JSON.stringify(a) === JSON.stringify(b)),
    switchMap((params) =>
      this.retry.pipe(
        startWith(undefined),
        switchMap(() => {
          this.loading.set(true);
          this.loadError.set(null);
          return forkJoin([
            params.brandId ? this.brandObservable$(params.brandId) : of(undefined),
            params.brandId ? of(undefined) : this.brandsObservable$(params.page, params.search),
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

  private brandsObservable$(page: number, search: string): Observable<ItemList> {
    const trimmed = search.trim();

    return this.#itemsClient.list(
      new ItemsRequest({
        fields: new ItemFields({
          nameOnly: true,
        }),
        language: this.#languageService.language,
        limit: 500,
        options: new ItemListOptions({
          name: trimmed ? '%' + trimmed + '%' : undefined,
          typeId: ItemType.ITEM_TYPE_BRAND,
        }),
        order: ItemsRequest.Order.NAME,
        page,
      }),
    );
  }

  private brandObservable$(brandId: string): Observable<{
    concepts: ItemParent[];
    engines: ItemParent[];
    item: Item;
    vehicles: ItemParent[];
  }> {
    return this.#itemsClient.item(new ItemRequest({id: brandId, language: this.#languageService.language})).pipe(
      catchError((error: unknown) => {
        if (!isNotFoundError(error)) return throwError(() => error);
        this.#notFound.report();
        return EMPTY;
      }),
      switchMap((item) => this.brandItemsObservable(item)),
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
