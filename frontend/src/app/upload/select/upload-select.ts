import type {OnInit} from '@angular/core';
import type {Item, ItemList, ItemParent, Pages} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {AsyncPipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, inject, signal} from '@angular/core';
import {toObservable} from '@angular/core/rxjs-interop';
import {form, FormField} from '@angular/forms/signals';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {
  ItemFields,
  ItemListOptions,
  ItemParentFields,
  ItemParentListOptions,
  ItemParentsRequest,
  ItemRequest,
  ItemsRequest,
  ItemType,
} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {perspectiveIDLogotype, perspectiveIDMixed} from '@services/picture';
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
  switchMap,
  tap,
} from 'rxjs';

import {chunk} from '../../chunk';
import {Paginator} from '../../paginator/paginator/paginator';
import {ToastsService} from '../../toasts/toasts.service';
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
  readonly #toastService = inject(ToastsService);
  readonly #itemsClient = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);

  readonly #search = signal('');
  protected readonly search = form(this.#search);
  readonly #search$ = toObservable(this.#search);
  protected readonly loading = signal(false);
  protected readonly conceptsOpen = signal(false);

  protected readonly data$: Observable<{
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
        page: Number.parseInt(params.get('page') ?? '', 10),
      })),
    ),
  ]).pipe(
    map(([search, query]) => ({brandId: query.brandId, page: query.page, search})),
    distinctUntilChanged((a, b) => JSON.stringify(a) === JSON.stringify(b)),
    tap(() => {
      this.loading.set(true);
    }),
    switchMap((params) => {
      const brandId = params.brandId;
      const page = params.page;

      return forkJoin([
        brandId ? this.brandObservable$(brandId) : of(undefined),
        brandId ? of(undefined) : this.brandsObservable$(page, params.search),
        // finalize here, not a trailing tap: brandObservable$/brandsObservable$ catch their
        // errors into EMPTY, which makes forkJoin complete without emitting - the tap after this
        // switchMap would then never run and the spinner would stay forever.
      ]).pipe(
        finalize(() => {
          this.loading.set(false);
        }),
      );
    }),
    map(([brand, brands]) => ({
      brand,
      brands: chunk(brands?.items ?? [], 6),
      paginator: brands?.paginator,
    })),
  );

  protected readonly perspectiveIDLogotype = perspectiveIDLogotype;
  protected readonly perspectiveIDMixed = perspectiveIDMixed;

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.UPLOAD_SELECT});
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
            name: trimmed ? '%' + trimmed + '%' : undefined,
            typeId: ItemType.ITEM_TYPE_BRAND,
          }),
          order: ItemsRequest.Order.NAME,
          page,
        }),
      )
      .pipe(
        catchError((err: unknown) => {
          this.#toastService.handleError(err);
          return EMPTY;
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
      catchError(() => {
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
      this.#itemsClient
        .getItemParents(
          new ItemParentsRequest({
            fields: new ItemParentFields({
              item: new ItemFields({
                childsCount: true,
                nameHtml: true,
              }),
            }),
            language: this.#languageService.language,
            limit: 500,
            options: new ItemParentListOptions({
              item: new ItemListOptions({
                isNotConcept: true,
                typeId: ItemType.ITEM_TYPE_VEHICLE,
              }),
              parentId: item.id,
            }),
            order: ItemParentsRequest.Order.AUTO,
          }),
        )
        .pipe(
          map((response) => response.items ?? []),
          catchError((err: unknown) => {
            this.#toastService.handleError(err);
            return EMPTY;
          }),
        ),
      this.#itemsClient
        .getItemParents(
          new ItemParentsRequest({
            fields: new ItemParentFields({
              item: new ItemFields({
                childsCount: true,
                nameHtml: true,
              }),
            }),
            language: this.#languageService.language,
            limit: 500,
            options: new ItemParentListOptions({
              item: new ItemListOptions({
                isNotConcept: true,
                typeId: ItemType.ITEM_TYPE_ENGINE,
              }),
              parentId: item.id,
            }),
            order: ItemParentsRequest.Order.AUTO,
          }),
        )
        .pipe(
          map((response) => response.items ?? []),
          catchError((err: unknown) => {
            this.#toastService.handleError(err);
            return EMPTY;
          }),
        ),
      this.#itemsClient
        .getItemParents(
          new ItemParentsRequest({
            fields: new ItemParentFields({
              item: new ItemFields({
                childsCount: true,
                nameHtml: true,
              }),
            }),
            language: this.#languageService.language,
            limit: 500,
            options: new ItemParentListOptions({
              item: new ItemListOptions({
                isConcept: true,
              }),
              parentId: item.id,
            }),
            order: ItemParentsRequest.Order.AUTO,
          }),
        )
        .pipe(
          map((response) => response.items ?? []),
          catchError((err: unknown) => {
            this.#toastService.handleError(err);
            return EMPTY;
          }),
        ),
    ]);
  }
}
