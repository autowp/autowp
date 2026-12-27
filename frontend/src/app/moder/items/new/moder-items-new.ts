import type {PictureItem} from '@grpc/spec.pb';
import type {InvalidParams} from '@utils/invalid-params.pipe';
import type {Observable} from 'rxjs';

import {ChangeDetectionStrategy, Component, computed, DestroyRef, effect, inject, signal} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, NavigationEnd, Router, RouterLink} from '@angular/router';
import {
  CreateItemRequest,
  Item,
  ItemFields,
  ItemListOptions,
  ItemParentFields,
  ItemParentListOptions,
  ItemParentsRequest,
  ItemRequest,
  ItemType,
  PictureFields,
  PictureItemFields,
  PictureItemListOptions,
  PictureItemsRequest,
  PictureItemType,
  PicturesRequest,
} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {GrpcStatusEvent} from '@ngx-grpc/common';
import {CatalogueDetailsApi} from '@services/catalogue-details-api';
import {allowedItemTypeCombinations} from '@services/item';
import {ItemParentsApi} from '@services/item-parents-api';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {PicturesApi} from '@services/pictures-api';
import {browserWindow} from '@utils/browser-window';
import {numericEnumValue} from '@utils/numeric-enum-value';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {getItemTypeTranslation} from '@utils/translations';
import {extractFieldViolations, fieldViolations2InvalidParams, isNotFoundError, notFoundError} from 'app/grpc';
import {ToastsService} from 'app/toasts/toasts.service';
import {RemarkModule} from 'ngx-remark';
import {distinctUntilChanged, filter, firstValueFrom, forkJoin, map, of, startWith, switchMap} from 'rxjs';

import type {ItemMetaFormResult} from '../item-meta-form/item-meta-form';

import {ItemMetaForm, itemMetaFormResultsToAPIItem} from '../item-meta-form/item-meta-form';

const Mode = CreateItemRequest.Mode;

interface CreationForm {
  children: Item[];
  item: Item;
  parent: Item | null;
  pictures: PictureItem[];
  vehicleTypeIDs: string[];
}

@Component({
  selector: 'app-moder-items-new',
  imports: [RouterLink, ItemMetaForm, ResourceStatus, RemarkModule],
  templateUrl: './moder-items-new.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerItemsNew {
  readonly #router = inject(Router);
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #toastService = inject(ToastsService);
  readonly #catalogue = inject(CatalogueDetailsApi);
  readonly #parentsApi = inject(ItemParentsApi);
  readonly #items = inject(ItemsClient);
  readonly #pictures = inject(PicturesApi);
  readonly #language = inject(LanguageService).language;
  readonly #notFound = inject(NotFoundService);
  readonly #destroy = inject(DestroyRef);
  readonly #window = browserWindow();
  protected readonly Mode = Mode;
  protected readonly mode: CreateItemRequest.Mode = this.#route.snapshot.data['creationMode'] as CreateItemRequest.Mode;
  protected readonly invalidParams = signal<InvalidParams>({});
  protected readonly sending = signal(false);
  readonly #params = toSignal(
    this.#router.events.pipe(
      filter((event) => event instanceof NavigationEnd),
      startWith(null),
      map(() => {
        const route = this.#route.snapshot;
        return {
          parentId:
            (this.mode === Mode.MODE_UNSPECIFIED ? route.queryParamMap.get('parent_id') : route.paramMap.get('id')) ??
            '',
          type: numericEnumValue(ItemType, Number(route.queryParamMap.get('item_type_id')), ItemType.ITEM_TYPE_UNKNOWN),
        };
      }),
      distinctUntilChanged((a, b) => a.parentId === b.parentId && a.type === b.type),
    ),
    {requireSync: true},
  );
  protected readonly title = computed(() => getItemTypeTranslation(this.#params().type, 'new-item'));
  protected readonly resource = rxResource({
    params: () => this.#params(),
    stream: ({params}) => {
      const {parentId, type} = params;
      if (!parentId && this.mode !== Mode.MODE_UNSPECIFIED) return notFoundError();
      const parent$: Observable<Item | null> = parentId
        ? this.#items.item(
            new ItemRequest({
              id: parentId,
              language: this.#language,
              fields: new ItemFields({
                nameHtml: true,
                ...(this.mode === Mode.MODE_UNSPECIFIED
                  ? {}
                  : {fullName: true, location: true, meta: true, nameDefault: true, nameText: true}),
              }),
            }),
          )
        : of(null);
      return forkJoin({
        parent: parent$.pipe(
          switchMap((parent) => this.vehicleTypes(parent).pipe(map((vehicleTypeIDs) => ({parent, vehicleTypeIDs})))),
        ),
        children: this.mode === Mode.MODE_GROUP_CHILDREN ? this.children(parentId, type) : of([] as Item[]),
        pictures: this.mode === Mode.MODE_GROUP_PICTURES ? this.pictures(parentId) : of([] as PictureItem[]),
      }).pipe(
        map(({parent: {parent, vehicleTypeIDs}, children, pictures}): CreationForm => {
          const item =
            parent && this.mode !== Mode.MODE_UNSPECIFIED
              ? new Item(parent.toObject())
              : new Item({isConceptInherit: [ItemType.ITEM_TYPE_ENGINE, ItemType.ITEM_TYPE_VEHICLE].includes(type)});
          if (this.mode !== Mode.MODE_GROUP_PICTURES) item.itemTypeId = type;
          item.isGroup = this.mode === Mode.MODE_GROUP_CHILDREN;
          return {item, parent, vehicleTypeIDs, children, pictures};
        }),
      );
    },
  });
  protected readonly data = computed(() => (this.resource.hasValue() ? this.resource.value() : undefined));
  protected readonly empty = computed(() => {
    const data = this.data();
    return (
      !!data &&
      ((this.mode === Mode.MODE_GROUP_CHILDREN && !data.children.length) ||
        (this.mode === Mode.MODE_GROUP_PICTURES && !data.pictures.length))
    );
  });

  constructor() {
    effect(() => {
      this.#params();
      this.invalidParams.set({});
      this.#pageEnv.set({layout: {isAdminPage: true}, ...this.page()});
    });
    effect(() => {
      if (isNotFoundError(this.resource.error())) this.#notFound.report();
    });
  }

  private page() {
    switch (this.mode) {
      case Mode.MODE_GROUP_CHILDREN:
        return {pageId: PageId.MODER_ITEM_CATALOGUE_ORGANIZE};
      case Mode.MODE_GROUP_PICTURES:
        return {pageId: PageId.MODER_ITEM};
      case Mode.MODE_UNSPECIFIED:
        return {pageId: PageId.MODER_ITEM_NEW, title: this.title()};
    }
  }

  private vehicleTypes(parent: Item | null) {
    if (!parent || ![ItemType.ITEM_TYPE_TWINS, ItemType.ITEM_TYPE_VEHICLE].includes(parent.itemTypeId))
      return of([] as string[]);
    return this.#catalogue
      .vehicleTypes(parent.id)
      .pipe(map((res) => (res.items ?? []).map((row) => row.vehicleTypeId)));
  }

  private children(parentId: string, type: ItemType) {
    const typeIds = allowedItemTypeCombinations[type];
    if (!typeIds.length) return of([] as Item[]);
    return this.#parentsApi
      .getItemParents(
        new ItemParentsRequest({
          language: this.#language,
          fields: new ItemParentFields({item: new ItemFields({nameHtml: true})}),
          options: new ItemParentListOptions({parentId, item: new ItemListOptions({typeIds})}),
          order: ItemParentsRequest.Order.AUTO,
        }),
      )
      .pipe(map((res) => (res.items ?? []).flatMap((row) => (row.item ? [row.item] : []))));
  }

  private pictures(itemId: string) {
    return this.#pictures
      .getPictureItems(
        new PictureItemsRequest({
          language: this.#language,
          fields: new PictureItemFields({
            picture: new PicturesRequest({fields: new PictureFields({nameText: true, thumbMedium: true})}),
          }),
          options: new PictureItemListOptions({itemId, typeId: PictureItemType.PICTURE_ITEM_CONTENT}),
        }),
      )
      .pipe(map((res) => res.items ?? []));
  }

  protected async submit(data: CreationForm, event: ItemMetaFormResult) {
    if (this.sending() || data !== this.data() || this.empty()) return;
    const item = itemMetaFormResultsToAPIItem(event);
    item.itemTypeId = data.item.itemTypeId;
    this.sending.set(true);
    this.invalidParams.set({});
    try {
      const result = await firstValueFrom(
        this.#items.createItem(
          new CreateItemRequest({
            item,
            parentId: data.parent?.id ?? '0',
            mode: this.mode,
            childIds: event.items,
            pictureIds: event.pictures,
            vehicleTypeIds: [ItemType.ITEM_TYPE_TWINS, ItemType.ITEM_TYPE_VEHICLE].includes(item.itemTypeId)
              ? event.vehicle_type_id
              : [],
          }),
        ),
      );
      if (this.current(data)) this.openResult(result.id, data);
    } catch (error: unknown) {
      if (!this.current(data)) return;
      const violations = error instanceof GrpcStatusEvent ? extractFieldViolations(error) : [];
      this.invalidParams.set(fieldViolations2InvalidParams(violations));
      if (!violations.length) this.#toastService.handleError(error);
    } finally {
      this.sending.set(false);
    }
  }

  private current(data: CreationForm) {
    return !this.#destroy.destroyed && data === this.data();
  }

  private openResult(id: string, data: CreationForm) {
    const destination = this.mode === Mode.MODE_GROUP_CHILDREN ? data.parent?.id : id;
    try {
      this.#window?.localStorage.setItem('last_item', destination ?? id);
    } catch {
      // Remembering the last item is optional when browser storage is disabled.
    }
    const tabs = {
      [Mode.MODE_GROUP_CHILDREN]: 'catalogue',
      [Mode.MODE_GROUP_PICTURES]: 'pictures',
      [Mode.MODE_UNSPECIFIED]: undefined,
    };
    const tab = tabs[this.mode];
    void this.#router.navigate(['/moder/items/item', destination], {queryParams: {tab}});
  }
}
