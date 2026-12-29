import type {OnInit} from '@angular/core';
import type {ParamMap} from '@angular/router';
import type {Item} from '@grpc/models';

import {ChangeDetectionStrategy, Component, computed, DestroyRef, effect, inject, signal} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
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
} from '@grpc/models';
import {ItemParentsApi} from '@services/item-parents-api';
import {ItemsApi} from '@services/items-api';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {PicturesApi} from '@services/pictures-api';
import {browserWindow} from '@utils/browser-window';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {firstValueFrom, map, switchMap, timer} from 'rxjs';

import {chunk} from '../../../../chunk';
import {Paginator} from '../../../../paginator/paginator/paginator';
import {ToastsService} from '../../../../toasts/toasts.service';
import {ModerPictureMoveItem} from './item/moder-picture-move-item';

export interface PictureItemMoveSelection {
  itemId: string;
  perspectiveId: number;
  type: PictureItemType;
}

interface SelectItemParams {
  selection: PictureItemMoveSelection;
  src: SrcSelection;
}

interface SrcSelection {
  id: string;
  perspectiveId: number;
  srcItemID: null | string;
  srcType: PictureItemType;
}

function moveSource(id: string, params: ParamMap): null | SrcSelection {
  const srcItemID = params.get('src_item_id');
  const rawType = params.get('src_type');
  const rawPerspective = params.get('src_perspective') ?? '0';
  if (!/^\d+$/u.test(rawPerspective) || Number(rawPerspective) > 2_147_483_647) return null;
  const perspectiveId = Number(rawPerspective);
  if (!/^[1-9]\d*$/u.test(id)) return null;
  if (srcItemID === null && rawType === null)
    return {id, srcItemID, perspectiveId, srcType: PictureItemType.PICTURE_ITEM_UNKNOWN};
  if (!srcItemID || !/^[1-9]\d*$/u.test(srcItemID)) return null;
  for (const srcType of [
    PictureItemType.PICTURE_ITEM_CONTENT,
    PictureItemType.PICTURE_ITEM_AUTHOR,
    PictureItemType.PICTURE_ITEM_COPYRIGHTS,
  ]) {
    if (rawType === srcType) return {id, srcItemID, perspectiveId, srcType};
  }
  return null;
}

@Component({
  selector: 'app-moder-pictures-item-move',
  imports: [RouterLink, Paginator, ModerPictureMoveItem, ResourceStatus],
  templateUrl: './moder-pictures-item-move.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerPicturesItemMove implements OnInit {
  readonly #destroy = inject(DestroyRef);
  readonly #router = inject(Router);
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #parentsApi = inject(ItemParentsApi);
  readonly #itemsApi = inject(ItemsApi);
  readonly #languageService = inject(LanguageService);
  readonly #picturesApi = inject(PicturesApi);
  readonly #toastService = inject(ToastsService);
  readonly #notFound = inject(NotFoundService);
  readonly #window = browserWindow();

  protected readonly saving = signal(false);
  protected readonly conceptsExpanded = signal(false);

  readonly #params = toSignal(this.#route.paramMap, {requireSync: true});
  protected readonly query = toSignal(this.#route.queryParamMap, {requireSync: true});
  protected readonly id = computed(() => this.#params().get('id') ?? '');
  protected readonly src = computed(() => moveSource(this.id(), this.query()));
  protected readonly PictureItemType = PictureItemType;
  protected readonly active = computed(() => {
    const source = this.src();
    if (!source) return undefined;
    if (source.srcType === PictureItemType.PICTURE_ITEM_AUTHOR) return 'authors';
    if (source.srcType === PictureItemType.PICTURE_ITEM_COPYRIGHTS) return 'copyrights';
    const tabs = source.srcItemID
      ? ['factories', 'museums', 'persons']
      : ['factories', 'museums', 'persons', 'authors', 'copyrights'];
    return tabs.find((tab) => this.query().get('show_' + tab)) ?? 'brands';
  });
  protected readonly brandId = computed(() => (this.active() === 'brands' ? this.query().get('brand_id') : undefined));
  readonly #brand = computed(() => {
    const id = this.brandId();
    return id === '' ? undefined : (id ?? undefined);
  });
  protected readonly museumsResource = this.listResource('museums', ItemType.ITEM_TYPE_MUSEUM);
  protected readonly factoriesResource = this.listResource('factories', ItemType.ITEM_TYPE_FACTORY);
  protected readonly personsResource = this.listResource('persons', ItemType.ITEM_TYPE_PERSON, 'person_search');
  protected readonly authorsResource = this.listResource('authors', ItemType.ITEM_TYPE_PERSON, 'author_search');
  protected readonly copyrightsResource = this.listResource('copyrights', ItemType.ITEM_TYPE_COPYRIGHT);
  protected readonly vehiclesResource = this.children(ItemType.ITEM_TYPE_VEHICLE);
  protected readonly enginesResource = this.children(ItemType.ITEM_TYPE_ENGINE);
  protected readonly conceptsResource = rxResource({
    params: this.#brand,
    stream: ({params: parentId}) =>
      this.#itemsApi.list(
        ItemsRequest.create({
          fields: ItemFields.create({nameHtml: true}),
          language: this.#languageService.language,
          limit: 500,
          page: 1,
          options: ItemListOptions.create({
            ancestor: ItemParentCacheListOptions.create({parentId}),
            isConcept: true,
            typeId: ItemType.ITEM_TYPE_VEHICLE,
          }),
        }),
      ),
  });
  protected readonly brandsResource = this.listResource('brands', ItemType.ITEM_TYPE_BRAND, 'brand_search');
  protected readonly brands = computed(() => {
    if (!this.brandsResource.hasValue()) return undefined;
    const result = this.brandsResource.value();
    return {items: chunk<Item>(result.items, 6), paginator: result.paginator};
  });

  constructor() {
    effect(() => {
      if (!this.src()) this.#notFound.report();
    });
  }

  private children(typeId: ItemType) {
    return rxResource({
      params: this.#brand,
      stream: ({params: parentId}) =>
        this.#parentsApi
          .getItemParents(
            ItemParentsRequest.create({
              fields: ItemParentFields.create({item: ItemFields.create({childsCount: true, nameHtml: true})}),
              language: this.#languageService.language,
              limit: 500,
              options: ItemParentListOptions.create({item: ItemListOptions.create({typeId}), parentId}),
              order: ItemParentsRequest.Order.NAME,
            }),
          )
          .pipe(map((response) => response.items)),
    });
  }

  private listResource(tab: string, typeId: ItemType, searchParam?: string) {
    return rxResource({
      params: () => {
        if (this.active() !== tab || this.brandId()) return undefined;
        const query = this.query();
        return {
          page: pageNumber(query.getAll('page')),
          search: searchParam ? query.get(searchParam)?.trim() : undefined,
        };
      },
      stream: ({params: {page, search}}) =>
        timer(searchParam ? 30 : 0).pipe(
          switchMap(() =>
            this.#itemsApi.list(
              ItemsRequest.create({
                fields: ItemFields.create({nameHtml: true}),
                language: this.#languageService.language,
                limit: typeId === ItemType.ITEM_TYPE_BRAND ? 200 : 50,
                page,
                options: ItemListOptions.create({typeId, name: search ? '%' + search + '%' : undefined}),
              }),
            ),
          ),
        ),
    });
  }

  protected search(param: string, value: string): void {
    void this.#router.navigate([], {
      relativeTo: this.#route,
      queryParams: {[param]: value || null, page: null},
      queryParamsHandling: 'merge',
      replaceUrl: true,
    });
  }

  ngOnInit(): void {
    this.#pageEnv.set({
      layout: {isAdminPage: true},
      pageId: PageId.MODER_PICTURE_MOVE,
    });
  }

  protected async selectItem({
    selection,
    src: {id, srcItemID, srcType, perspectiveId: expectedPerspectiveId},
  }: SelectItemParams): Promise<void> {
    const route = this.#route.snapshot;
    const current = moveSource(route.paramMap.get('id') ?? '', route.queryParamMap);
    if (
      this.saving() ||
      current?.id !== id ||
      current.srcItemID !== srcItemID ||
      current.srcType !== srcType ||
      current.perspectiveId !== expectedPerspectiveId
    )
      return;
    const navigation = this.#router.lastSuccessfulNavigation();
    const perspectiveId = selection.perspectiveId;
    this.saving.set(true);
    try {
      const request =
        srcItemID && srcType !== PictureItemType.PICTURE_ITEM_UNKNOWN
          ? this.#picturesApi.setPictureItemItemID(
              SetPictureItemItemIDRequest.create({
                pictureId: id,
                itemId: srcItemID,
                newItemId: selection.itemId,
                type: srcType,
                expectedPerspectiveId,
                perspectiveId,
              }),
            )
          : this.#picturesApi.createPictureItem(
              CreatePictureItemRequest.create({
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
