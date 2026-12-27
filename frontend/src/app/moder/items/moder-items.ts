import type {OnInit} from '@angular/core';
import type {Item, Spec, VehicleType} from '@grpc/spec.pb';
import type {NgbTypeaheadSelectItemEvent} from '@ng-bootstrap/ng-bootstrap';
import type {CatalogueListItem} from '@utils/list-item/catalogue-item-card';
import type {Observable} from 'rxjs';

import {AsyncPipe} from '@angular/common';
import {
  ChangeDetectionStrategy,
  ChangeDetectorRef,
  Component,
  computed,
  DestroyRef,
  inject,
  signal,
} from '@angular/core';
import {rxResource, takeUntilDestroyed, toSignal} from '@angular/core/rxjs-interop';
import {form, FormField, maxLength} from '@angular/forms/signals';
import {ActivatedRoute, Router, RouterLink} from '@angular/router';
import {
  ItemFields,
  ItemListOptions,
  ItemParentCacheListOptions,
  ItemsRequest,
  ItemType,
  ItemVehicleTypeListOptions,
  PictureItemListOptions,
  PictureItemType,
  PictureListOptions,
  PicturesRequest,
  PreviewPicturesRequest,
} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {NgbTypeahead} from '@ng-bootstrap/ng-bootstrap';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {SpecService} from '@services/spec';
import {VehicleTypeService} from '@services/vehicle-type';
import {CatalogueItemCard, cataloguePreviews} from '@utils/list-item/catalogue-item-card';
import {numericEnumValue} from '@utils/numeric-enum-value';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {getVehicleTypeTranslation} from '@utils/translations';
import {debounceTime, distinctUntilChanged, map, shareReplay, Subject, tap} from 'rxjs';

import {convertChildsCounts} from '../../catalogue/catalogue-service';
import {Paginator} from '../../paginator/paginator/paginator';
import {createItemTypeahead} from '../item-typeahead';

interface APISpecInItems extends Spec.AsProtobufJSON {
  deep?: number;
}

interface APIVehicleTypeInItems {
  deep?: number;
  id: string;
  name: string;
}

function toPlainSpec(options: APISpecInItems[], deep: number): APISpecInItems[] {
  const result: APISpecInItems[] = [];
  for (const item of options) {
    item.deep = deep;
    result.push(item);
    for (const subitem of toPlainSpec(item.childs ?? [], deep + 1)) {
      result.push(subitem);
    }
  }
  return result;
}

function toPlainVehicleType(options: VehicleType[], deep: number): APIVehicleTypeInItems[] {
  const result: APIVehicleTypeInItems[] = [];
  for (const item of options) {
    result.push({
      deep,
      id: item.id,
      name: getVehicleTypeTranslation(item.name),
    });
    for (const subitem of toPlainVehicleType(item.childs ?? [], deep + 1)) {
      result.push(subitem);
    }
  }
  return result;
}

const defaultOrder = ItemsRequest.Order.ID_DESC;

@Component({
  selector: 'app-items',
  imports: [ResourceStatus, RouterLink, FormField, NgbTypeahead, Paginator, AsyncPipe, CatalogueItemCard],
  templateUrl: './moder-items.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerItems implements OnInit {
  readonly #vehicleTypeService = inject(VehicleTypeService);
  readonly #specService = inject(SpecService);
  readonly #route = inject(ActivatedRoute);
  readonly #router = inject(Router);
  readonly #pageEnv = inject(PageEnvService);
  readonly #itemsClient = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);
  readonly #destroyRef = inject(DestroyRef);
  readonly #cdr = inject(ChangeDetectorRef);

  readonly #filterModel = signal({
    name: '',
    nameExclude: '',
    itemTypeID: '0',
    vehicleTypeID: '',
    vehicleChildsTypeID: '',
    specID: '',
    noParent: false,
    text: '',
    fromYear: '',
    toYear: '',
    order: String(defaultOrder),
    ancestorQuery: '',
  });
  protected readonly filterForm = form(this.#filterModel, (path) => {
    maxLength(path.fromYear, 4);
    maxLength(path.toYear, 4);
  });
  protected ancestorID = '';
  readonly #textInput = new Subject<boolean>();

  protected readonly ancestorsDataSource = createItemTypeahead();

  protected readonly vehicleTypeOptions$: Observable<APIVehicleTypeInItems[]> = this.#vehicleTypeService
    .getTypes$()
    .pipe(
      map((types) => toPlainVehicleType(types, 0)),
      shareReplay({bufferSize: 1, refCount: false}),
    );

  protected readonly specOptions$ = this.#specService.specs$.pipe(map((types) => toPlainSpec(types, 0)));

  readonly #params = toSignal(
    this.#route.queryParamMap.pipe(
      map((params) => ({
        ancestorID: params.get('ancestor_id') ?? '',
        fromYear: Number.parseInt(params.get('from_year') ?? '', 10) || null,
        itemTypeID: numericEnumValue(
          ItemType,
          Number.parseInt(params.get('item_type_id') ?? '', 10),
          ItemType.ITEM_TYPE_UNKNOWN,
        ),
        listMode: !!params.get('list'),
        name: (params.get('name') ?? '').trim(),
        nameExclude: (params.get('name_exclude') ?? '').trim(),
        noParent: !!params.get('no_parent'),
        order: numericEnumValue(ItemsRequest.Order, Number(params.get('order') ?? defaultOrder), defaultOrder),
        page: pageNumber(params.getAll('page')),
        specID: Number.parseInt(params.get('spec_id') ?? '', 10) || null,
        text: params.get('text') ?? '',
        toYear: Number.parseInt(params.get('to_year') ?? '', 10) || null,
        vehicleChildsTypeID: Number.parseInt(params.get('vehicle_childs_type_id') ?? '', 10) || null,
        vehicleTypeID:
          params.get('vehicle_type_id') === 'empty'
            ? 'empty'
            : Number.parseInt(params.get('vehicle_type_id') ?? '', 10) || null,
      })),
      distinctUntilChanged((a, b) => JSON.stringify(a) === JSON.stringify(b)),
      tap((params) => {
        this.#textInput.next(false);
        const ancestorLabel = params.ancestorID ? '#' + params.ancestorID : '';
        this.#filterModel.update((current) => ({
          ...current,
          ancestorQuery: params.ancestorID === this.ancestorID ? current.ancestorQuery : ancestorLabel,
          name: params.name,
          nameExclude: params.nameExclude,
          itemTypeID: String(params.itemTypeID),
          vehicleTypeID: String(params.vehicleTypeID ?? ''),
          vehicleChildsTypeID: String(params.vehicleChildsTypeID ?? ''),
          specID: String(params.specID ?? ''),
          noParent: params.noParent,
          text: params.text,
          fromYear: String(params.fromYear ?? ''),
          toYear: String(params.toYear ?? ''),
          order: String(params.order),
        }));
        this.ancestorID = params.ancestorID;
        this.#cdr.markForCheck();
      }),
    ),
    {requireSync: true},
  );
  protected readonly resource = rxResource({
    params: () => this.#params(),
    stream: ({params}) => {
      let fields = new ItemFields({
        nameHtml: true,
      });
      let limit = 500;
      if (!params.listMode) {
        fields = new ItemFields({
          acceptedPicturesCount: true,
          canEditSpecs: true,
          categories: new ItemsRequest({
            fields: new ItemFields({nameHtml: true}),
          }),
          childsCount: true,
          childsCounts: true,
          description: true,
          design: true,
          engineVehicles: new ItemsRequest({
            fields: new ItemFields({nameHtml: true, route: true}),
          }),
          hasText: true,
          nameDefault: true,
          nameHtml: true,
          previewPictures: new PreviewPicturesRequest({
            pictures: new PicturesRequest({
              options: new PictureListOptions({
                pictureItem: new PictureItemListOptions({typeId: PictureItemType.PICTURE_ITEM_CONTENT}),
              }),
            }),
          }),
          route: true,
          specsRoute: true,
          twins: new ItemsRequest(),
        });
        limit = 10;
      }

      return this.#itemsClient
        .list(
          new ItemsRequest({
            fields,
            language: this.#languageService.language,
            limit,
            options: new ItemListOptions({
              ancestor: params.ancestorID
                ? new ItemParentCacheListOptions({parentId: params.ancestorID, excludeSelf: true})
                : undefined,
              beginYear: params.fromYear ?? undefined,
              descendant: params.vehicleChildsTypeID
                ? new ItemParentCacheListOptions({
                    excludeSelf: true,
                    itemVehicleTypeByItemId: new ItemVehicleTypeListOptions({
                      vehicleTypeId: String(params.vehicleChildsTypeID),
                    }),
                  })
                : undefined,
              endYear: params.toYear ?? undefined,
              itemVehicleType:
                params.vehicleTypeID && params.vehicleTypeID !== 'empty'
                  ? new ItemVehicleTypeListOptions({vehicleTypeId: '' + params.vehicleTypeID})
                  : undefined,
              name: params.name ? params.name + '%' : undefined,
              nameExclude: params.nameExclude ? params.nameExclude + '%' : undefined,
              noParent: params.noParent,
              noVehicleType: params.vehicleTypeID === 'empty',
              specId: params.specID ? '' + params.specID : undefined,
              text: params.text || undefined,
              typeId: params.itemTypeID || undefined,
            }),
            order: params.order,
            page: params.page,
          }),
        )
        .pipe(
          map((response) => {
            const items: CatalogueListItem[] = (response.items ?? []).map((item) => {
              return {
                acceptedPicturesCount: item.acceptedPicturesCount,
                canEditSpecs: item.canEditSpecs,
                categories: item.categories,
                childsCounts: item.childsCounts ? convertChildsCounts(item.childsCounts) : null,
                description: item.description,
                design: item.design,
                details: {
                  count: item.childsCount,
                  routerLink: item.route,
                },
                engineVehicles: item.engineVehicles,
                hasText: item.hasText,
                id: item.id,
                itemTypeId: item.itemTypeId,
                nameDefault: item.nameDefault,
                nameHtml: item.nameHtml,
                picturesRouterLink: item.route.length ? item.route.concat(['pictures']) : null,
                previewPictures: cataloguePreviews(item.previewPictures),
                produced: item.produced?.value,
                producedExactly: item.producedExactly,
                specsRouterLink: item.specsRoute.length ? item.specsRoute : null,
                twinsGroups: item.twins,
              };
            });

            return {
              items,
              listMode: params.listMode,

              paginator: response.paginator,
            };
          }),
        );
    },
  });
  protected readonly data = computed(() => (this.resource.hasValue() ? this.resource.value() : undefined));

  protected readonly ItemType = ItemType;
  protected readonly ItemsRequest = ItemsRequest;

  ngOnInit(): void {
    this.#textInput.pipe(debounceTime(300), takeUntilDestroyed(this.#destroyRef)).subscribe((pending) => {
      if (pending) this.applyFilters({});
    });
    this.#pageEnv.set({
      layout: {isAdminPage: true},
      pageId: PageId.MODER_ITEMS,
    });
  }

  protected ancestorFormatter(x: Item | string) {
    return typeof x === 'string' ? x : x.nameText;
  }

  protected ancestorOnSelect(e: NgbTypeaheadSelectItemEvent): void {
    // e.item is typed `any` by ng-bootstrap - ancestorsDataSource above is the only source
    // feeding this typeahead, and it resolves Item[].
    const selected = e.item as Item;
    e.preventDefault();
    this.ancestorID = selected.id;
    this.filterForm.ancestorQuery().value.set(selected.nameText);
    this.applyFilters({ancestor_id: selected.id});
  }

  protected clearAncestor(): void {
    this.filterForm.ancestorQuery().value.set('');
    this.applyFilters({ancestor_id: null});
  }

  protected onTextInput() {
    this.#textInput.next(true);
  }

  private applyFilters(changes: Record<string, null | string>) {
    this.#textInput.next(false);
    const values = this.#filterModel();
    void this.#router.navigate([], {
      queryParams: {
        page: null,
        name: values.name || null,
        name_exclude: values.nameExclude || null,
        from_year: values.fromYear || null,
        to_year: values.toYear || null,
        text: values.text || null,
        ...changes,
      },
      queryParamsHandling: 'merge',
    });
  }

  protected onItemTypeChanged() {
    this.applyFilters({item_type_id: Number(this.#filterModel().itemTypeID) ? this.#filterModel().itemTypeID : null});
  }

  protected onVehicleTypeChanged() {
    this.applyFilters({vehicle_type_id: this.#filterModel().vehicleTypeID || null});
  }

  protected onVehicleChildsTypeChanged() {
    this.applyFilters({vehicle_childs_type_id: this.#filterModel().vehicleChildsTypeID || null});
  }

  protected onSpecChanged() {
    this.applyFilters({spec_id: this.#filterModel().specID || null});
  }

  protected onNoParentChanged() {
    this.applyFilters({no_parent: this.#filterModel().noParent ? '1' : null});
  }

  protected onOrderChanged() {
    this.applyFilters({order: this.#filterModel().order || null});
  }
}
