import type {OnInit} from '@angular/core';
import type {ParamMap} from '@angular/router';
import type {Item, ItemParent, Pages} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {AsyncPipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, DestroyRef, inject, signal} from '@angular/core';
import {toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, Router, RouterLink} from '@angular/router';
import {
  CreatePictureItemRequest,
  ItemFields,
  ItemListOptions,
  ItemParentCacheListOptions,
  ItemParentFields,
  ItemParentListOptions,
  ItemParentsRequest,
  ItemsRequest,
  ItemType,
  PictureItemType,
  SetPictureItemItemIDRequest,
} from '@grpc/spec.pb';
import {ItemsClient, PicturesClient} from '@grpc/spec.pbsc';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {browserWindow} from '@utils/browser-window';
import {combineLatest, debounceTime, distinctUntilChanged, firstValueFrom, map, shareReplay, switchMap} from 'rxjs';

import {chunk} from '../../../../chunk';
import {Paginator} from '../../../../paginator/paginator/paginator';
import {ToastsService} from '../../../../toasts/toasts.service';
import {ModerPictureMoveItem} from './item/moder-picture-move-item';

export interface PictureItemMoveSelection {
  itemId: string;
  perspectiveId: number;
  type: PictureItemType;
}

interface HtmlAndSelectItemParams {
  html: string;
  selection: SelectItemParams;
}

interface SelectItemParams {
  selection: PictureItemMoveSelection;
  src: SrcSelection;
}

interface SrcSelection {
  id: string;
  srcItemID: null | string;
  srcType: PictureItemType;
}

function moveSource(id: string, params: ParamMap): null | SrcSelection {
  const srcItemID = params.get('src_item_id');
  const rawType = params.get('src_type');
  if (!/^[1-9]\d*$/u.test(id)) return null;
  if (srcItemID === null && rawType === null) return {id, srcItemID, srcType: PictureItemType.PICTURE_ITEM_UNKNOWN};
  if (!srcItemID || !/^[1-9]\d*$/u.test(srcItemID)) return null;
  for (const srcType of [
    PictureItemType.PICTURE_ITEM_CONTENT,
    PictureItemType.PICTURE_ITEM_AUTHOR,
    PictureItemType.PICTURE_ITEM_COPYRIGHTS,
  ]) {
    if (rawType === String(srcType)) return {id, srcItemID, srcType};
  }
  return null;
}

@Component({
  selector: 'app-moder-pictures-item-move',
  imports: [RouterLink, Paginator, ModerPictureMoveItem, AsyncPipe],
  templateUrl: './moder-pictures-item-move.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerPicturesItemMove implements OnInit {
  readonly #destroy = inject(DestroyRef);
  readonly #router = inject(Router);
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #itemsClient = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);
  readonly #picturesClient = inject(PicturesClient);
  readonly #toastService = inject(ToastsService);
  readonly #notFound = inject(NotFoundService);
  readonly #window = browserWindow();

  protected readonly saving = signal(false);
  protected readonly conceptsExpanded = signal(false);

  protected readonly id$ = this.#route.paramMap.pipe(
    map((params) => params.get('id') ?? ''),
    distinctUntilChanged(),
  );
  protected readonly src$ = combineLatest([this.id$, this.#route.queryParamMap]).pipe(
    map(([id, params]) => {
      const src = moveSource(id, params);
      if (!src) this.#notFound.report();
      return src;
    }),
    shareReplay({bufferSize: 1, refCount: true}),
  );
  readonly #srcItemID$ = this.src$.pipe(map((src) => src?.srcItemID));
  readonly #srcType$ = this.src$.pipe(map((src) => src?.srcType));

  readonly #isContentTypeOrEmpty$ = this.isSrcTypeOrEmpty$(PictureItemType.PICTURE_ITEM_CONTENT);
  protected readonly showBrands$ = this.#isContentTypeOrEmpty$;
  protected readonly showFactories$ = this.#isContentTypeOrEmpty$;
  protected readonly showMuseums$ = this.#isContentTypeOrEmpty$;
  protected readonly showPersons$ = this.#isContentTypeOrEmpty$;
  protected readonly showAuthors$ = this.isSrcTypeOrEmpty$(PictureItemType.PICTURE_ITEM_AUTHOR);
  protected readonly showCopyrights$ = this.isSrcTypeOrEmpty$(PictureItemType.PICTURE_ITEM_COPYRIGHTS);

  protected readonly showTabBar$ = combineLatest([
    this.showBrands$,
    this.showFactories$,
    this.showMuseums$,
    this.showPersons$,
    this.showAuthors$,
    this.showCopyrights$,
  ]).pipe(
    map(
      ([showBrands, showFactories, showMuseums, showPersons, showAuthors, showCopyrights]) =>
        showBrands && showFactories && showMuseums && showPersons && showAuthors && showCopyrights,
    ),
  );

  protected readonly factoriesActive$ = this.tabActive$('show_factories', PictureItemType.PICTURE_ITEM_CONTENT);
  protected readonly museumsActive$ = this.tabActive$('show_museums', PictureItemType.PICTURE_ITEM_CONTENT);
  protected readonly personsActive$ = this.tabActive$('show_persons', PictureItemType.PICTURE_ITEM_CONTENT);

  protected readonly authorsActive$ = combineLatest([
    this.showAuthors$,
    this.src$,
    this.#route.queryParamMap.pipe(
      map((params) => !!params.get('show_authors')),
      distinctUntilChanged(),
    ),
  ]).pipe(
    map(
      ([showAuthors, src, active]) =>
        showAuthors && !!src && !src.srcItemID && (active || src.srcType === PictureItemType.PICTURE_ITEM_AUTHOR),
    ),
    shareReplay({bufferSize: 1, refCount: false}),
  );

  protected readonly copyrightsActive$ = this.tabActive$('show_copyrights', PictureItemType.PICTURE_ITEM_COPYRIGHTS);

  protected readonly brandsActive$ = combineLatest([
    this.isSrcTypeOrEmpty$(PictureItemType.PICTURE_ITEM_CONTENT),
    this.factoriesActive$,
    this.museumsActive$,
    this.personsActive$,
    this.authorsActive$,
    this.copyrightsActive$,
  ]).pipe(
    map(
      ([srcTypeIsContentOrEmpty, showFactories, showMuseums, showPersons, showAuthors, showCopyrights]) =>
        srcTypeIsContentOrEmpty && !showFactories && !showMuseums && !showPersons && !showAuthors && !showCopyrights,
    ),
    shareReplay({bufferSize: 1, refCount: false}),
  );

  protected readonly query = toSignal(this.#route.queryParamMap, {requireSync: true});

  readonly #page$ = this.#route.queryParamMap.pipe(
    map((params) => Number.parseInt(params.get('page') ?? '', 10)),
    distinctUntilChanged(),
    shareReplay({bufferSize: 1, refCount: false}),
  );

  protected readonly brandId$ = this.#route.queryParamMap.pipe(
    map((params) => params.get('brand_id')),
    distinctUntilChanged(),
    shareReplay({bufferSize: 1, refCount: false}),
  );

  protected readonly museums$ = this.#page$.pipe(
    switchMap((page) =>
      this.getItems$(
        new ItemsRequest({
          fields: new ItemFields({nameHtml: true}),
          language: this.#languageService.language,
          limit: 50,
          options: new ItemListOptions({
            typeId: ItemType.ITEM_TYPE_MUSEUM,
          }),
          page,
        }),
        PictureItemType.PICTURE_ITEM_CONTENT,
      ),
    ),
  );

  protected readonly factories$ = this.#page$.pipe(
    switchMap((page) =>
      this.getItems$(
        new ItemsRequest({
          fields: new ItemFields({nameHtml: true}),
          language: this.#languageService.language,
          limit: 50,
          options: new ItemListOptions({
            typeId: ItemType.ITEM_TYPE_FACTORY,
          }),
          page,
        }),
        PictureItemType.PICTURE_ITEM_CONTENT,
      ),
    ),
  );

  protected readonly persons$: Observable<{items: HtmlAndSelectItemParams[]; paginator?: Pages | undefined}> =
    this.authorsAndPersons$('person_search', PictureItemType.PICTURE_ITEM_CONTENT);

  protected readonly authors$: Observable<{items: HtmlAndSelectItemParams[]; paginator?: Pages | undefined}> =
    this.authorsAndPersons$('author_search', PictureItemType.PICTURE_ITEM_AUTHOR);

  protected readonly copyrights$: Observable<{items: HtmlAndSelectItemParams[]; paginator?: Pages | undefined}> =
    this.#page$.pipe(
      switchMap((page) =>
        this.getItems$(
          new ItemsRequest({
            fields: new ItemFields({nameHtml: true}),
            language: this.#languageService.language,
            limit: 50,
            options: new ItemListOptions({
              typeId: ItemType.ITEM_TYPE_COPYRIGHT,
            }),
            page,
          }),
          PictureItemType.PICTURE_ITEM_COPYRIGHTS,
        ),
      ),
    );

  protected readonly vehicles$: Observable<ItemParent[]> = this.brandId$.pipe(
    switchMap((brandID) =>
      this.#itemsClient.getItemParents(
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
              typeId: ItemType.ITEM_TYPE_VEHICLE,
            }),
            // eslint-disable-next-line @typescript-eslint/prefer-nullish-coalescing -- An empty brand_id also means no filter.
            parentId: brandID || undefined,
          }),
          order: ItemParentsRequest.Order.NAME,
        }),
      ),
    ),
    map((response) => response.items ?? []),
  );

  protected readonly engines$: Observable<ItemParent[]> = this.brandId$.pipe(
    switchMap((brandID) =>
      this.#itemsClient.getItemParents(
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
              typeId: ItemType.ITEM_TYPE_ENGINE,
            }),
            // eslint-disable-next-line @typescript-eslint/prefer-nullish-coalescing -- An empty brand_id also means no filter.
            parentId: brandID || undefined,
          }),
          order: ItemParentsRequest.Order.NAME,
        }),
      ),
    ),
    map((response) => response.items ?? []),
  );

  protected readonly concepts$: Observable<{items: HtmlAndSelectItemParams[]; paginator?: Pages | undefined}> =
    this.brandId$.pipe(
      switchMap((brandID) =>
        this.getItems$(
          new ItemsRequest({
            fields: new ItemFields({
              nameHtml: true,
            }),
            language: this.#languageService.language,
            limit: 500,
            options: new ItemListOptions({
              ancestor: new ItemParentCacheListOptions({
                // eslint-disable-next-line @typescript-eslint/prefer-nullish-coalescing -- An empty brand_id also means no filter.
                parentId: brandID || undefined,
              }),
              isConcept: true,
              typeId: ItemType.ITEM_TYPE_VEHICLE,
            }),
            page: 1,
          }),
          PictureItemType.PICTURE_ITEM_CONTENT,
        ),
      ),
    );

  protected readonly brands$: Observable<{items: Item[][]; paginator?: Pages | undefined}> = this.searchPage$(
    'brand_search',
  ).pipe(
    switchMap(({page, search}) => {
      const trimmed = search.trim();

      return this.#itemsClient.list(
        new ItemsRequest({
          fields: new ItemFields({nameHtml: true}),
          language: this.#languageService.language,
          limit: 200,
          options: new ItemListOptions({
            name: trimmed ? '%' + trimmed + '%' : undefined,
            typeId: ItemType.ITEM_TYPE_BRAND,
          }),
          page,
        }),
      );
    }),
    map((response) => ({
      items: chunk<Item>(response.items ?? [], 6),
      paginator: response.paginator,
    })),
  );

  protected readonly PictureItemType = PictureItemType;

  private isSrcTypeOrEmpty$(pictureItemType: PictureItemType) {
    return this.#srcType$.pipe(
      map((srcType) => !srcType || srcType === pictureItemType),
      shareReplay({bufferSize: 1, refCount: false}),
    );
  }

  private tabActive$(param: string, pictureItemType: PictureItemType) {
    return combineLatest([
      this.isSrcTypeOrEmpty$(pictureItemType),
      this.#srcItemID$,
      this.#route.queryParamMap.pipe(
        map((params) => !!params.get(param)),
        distinctUntilChanged(),
      ),
    ]).pipe(
      map(([srcTypeIsContentOrEmpty, srcItemID, active]) => srcTypeIsContentOrEmpty && active && !srcItemID),
      shareReplay({bufferSize: 1, refCount: false}),
    );
  }

  private getItems$(
    request: ItemsRequest,
    selectionType: PictureItemType,
  ): Observable<{items: HtmlAndSelectItemParams[]; paginator?: Pages | undefined}> {
    return combineLatest([this.src$, this.#itemsClient.list(new ItemsRequest(request))]).pipe(
      map(([src, {items, paginator}]) => ({
        items: src
          ? (items ?? []).map((item) => ({
              html: item.nameHtml,
              selection: {
                selection: {
                  itemId: item.id,
                  perspectiveId: 0,
                  type: selectionType,
                },
                src,
              },
            }))
          : [],
        paginator,
      })),
    );
  }

  protected search(param: string, value: string): void {
    void this.#router.navigate([], {
      relativeTo: this.#route,
      queryParams: {[param]: value || null, page: null},
      queryParamsHandling: 'merge',
      replaceUrl: true,
    });
  }

  private searchPage$(param: string) {
    return this.#route.queryParamMap.pipe(
      map((query) => ({page: Number(query.get('page')) || 1, search: query.get(param) ?? ''})),
      distinctUntilChanged((a, b) => a.page === b.page && a.search === b.search),
      debounceTime(30),
    );
  }

  private authorsAndPersons$(
    searchParam: string,
    selectionType: PictureItemType,
  ): Observable<{items: HtmlAndSelectItemParams[]; paginator?: Pages | undefined}> {
    return this.searchPage$(searchParam).pipe(
      switchMap(({page, search}) => {
        const trimmed = search.trim();

        return this.getItems$(
          new ItemsRequest({
            fields: new ItemFields({nameHtml: true}),
            language: this.#languageService.language,
            limit: 50,
            options: new ItemListOptions({
              name: trimmed ? '%' + trimmed + '%' : undefined,
              typeId: ItemType.ITEM_TYPE_PERSON,
            }),
            page,
          }),
          selectionType,
        );
      }),
    );
  }

  ngOnInit(): void {
    this.#pageEnv.set({
      layout: {isAdminPage: true},
      pageId: PageId.MODER_PICTURE_MOVE,
    });
  }

  protected async selectItem({selection, src: {id, srcItemID, srcType}}: SelectItemParams): Promise<void> {
    const route = this.#route.snapshot;
    const current = moveSource(route.paramMap.get('id') ?? '', route.queryParamMap);
    if (this.saving() || current?.id !== id || current.srcItemID !== srcItemID || current.srcType !== srcType) return;
    const navigation = this.#router.lastSuccessfulNavigation();
    const perspectiveId = selection.perspectiveId;
    this.saving.set(true);
    try {
      const request =
        srcItemID && srcType
          ? this.#picturesClient.setPictureItemItemID(
              new SetPictureItemItemIDRequest({
                pictureId: id,
                itemId: srcItemID,
                newItemId: selection.itemId,
                type: srcType,
                perspectiveId,
              }),
            )
          : this.#picturesClient.createPictureItem(
              new CreatePictureItemRequest({
                pictureId: id,
                itemId: selection.itemId,
                type: selection.type,
                perspectiveId,
              }),
            );
      await firstValueFrom(request);
    } catch (error: unknown) {
      this.#toastService.handleError(error);
      this.saving.set(false);
      return;
    }

    try {
      if (
        this.#destroy.destroyed ||
        this.#router.currentNavigation() ||
        this.#router.lastSuccessfulNavigation() !== navigation
      )
        return;
      try {
        this.#window?.localStorage.setItem('last_item', selection.itemId);
      } catch {
        // Storage is optional in private browsing.
      }
      await this.#router.navigate(['/moder/pictures', id]);
    } finally {
      this.saving.set(false);
    }
  }

  protected toggleConcepts() {
    this.conceptsExpanded.set(!this.conceptsExpanded());
    return false;
  }
}
