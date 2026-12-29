import type {Item} from '@grpc/models';
import type {NgbTypeaheadSelectItemEvent} from '@ng-bootstrap/ng-bootstrap';
import type {Observable} from 'rxjs';

import {ChangeDetectionStrategy, Component, computed, inject, input, output, signal} from '@angular/core';
import {rxResource, toObservable, toSignal} from '@angular/core/rxjs-interop';
import {form, FormField} from '@angular/forms/signals';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {
  ItemFields,
  ItemListOptions,
  ItemParentFields,
  ItemParentListOptions,
  ItemParentsRequest,
  ItemParentType,
  ItemsRequest,
  ItemType,
} from '@grpc/models';
import {NgbDropdown, NgbDropdownMenu, NgbDropdownToggle, NgbTypeahead} from '@ng-bootstrap/ng-bootstrap';
import {AuthService, Role} from '@services/auth-service';
import {ItemParentsApi} from '@services/item-parents-api';
import {ItemsApi} from '@services/items-api';
import {LanguageService} from '@services/language';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {Paginator} from 'app/paginator/paginator/paginator';
import {ToastsService} from 'app/toasts/toasts.service';
import {catchError, debounceTime, distinctUntilChanged, firstValueFrom, map, of, switchMap} from 'rxjs';
@Component({
  selector: 'app-moder-items-item-catalogue',
  imports: [
    ResourceStatus,
    Paginator,
    RouterLink,
    NgbTypeahead,
    NgbDropdown,
    NgbDropdownToggle,
    NgbDropdownMenu,
    FormField,
  ],
  templateUrl: './moder-items-item-catalogue.html',
  styleUrl: './moder-items-item-catalogue.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerItemsItemCatalogue {
  readonly #query = toSignal(inject(ActivatedRoute).queryParamMap, {requireSync: true});
  readonly #auth = inject(AuthService);
  readonly #parentsApi = inject(ItemParentsApi);
  readonly #itemsApi = inject(ItemsApi);
  readonly #languageService = inject(LanguageService);
  readonly #toastService = inject(ToastsService);

  readonly saved = output();
  protected readonly busy = signal(false);
  protected readonly parentsParam = 'parents_page';
  protected readonly childrenParam = 'children_page';
  readonly #parentsPage = computed(() => pageNumber(this.#query().getAll(this.parentsParam)));
  readonly #childrenPage = computed(() => pageNumber(this.#query().getAll(this.childrenParam)));
  readonly item = input.required<Item>();
  protected readonly item$ = toObservable(this.item);

  protected readonly ItemType: typeof ItemType = ItemType;

  protected readonly itemQuery = form(signal(''));

  protected readonly canMove = this.#auth.hasRole(Role.CARS_MODER);

  protected readonly organizeTypeId = computed(() => {
    const type = this.item().itemTypeId;
    return type === ItemType.ITEM_TYPE_BRAND ? ItemType.ITEM_TYPE_VEHICLE : type;
  });

  protected readonly canHaveParentBrand = computed(() =>
    ([ItemType.ITEM_TYPE_ENGINE, ItemType.ITEM_TYPE_VEHICLE] as ItemType[]).includes(this.item().itemTypeId),
  );

  protected readonly canHaveParents = computed(() =>
    (
      [
        ItemType.ITEM_TYPE_BRAND,
        ItemType.ITEM_TYPE_CATEGORY,
        ItemType.ITEM_TYPE_ENGINE,
        ItemType.ITEM_TYPE_VEHICLE,
      ] as ItemType[]
    ).includes(this.item().itemTypeId),
  );

  protected readonly itemsDataSource: (text$: Observable<string>) => Observable<Item[]> = (text$: Observable<string>) =>
    this.item$.pipe(
      switchMap((item) =>
        text$.pipe(
          debounceTime(300),
          map((text) => text.trim()),
          distinctUntilChanged(),
          switchMap((query) => {
            if (query === '') {
              return of([]);
            }

            return this.#itemsApi
              .list(
                ItemsRequest.create({
                  fields: ItemFields.create({nameHtml: true, nameText: true}),
                  language: this.#languageService.language,
                  limit: 10,
                  skipPaginator: true,
                  options: ItemListOptions.create({
                    autocomplete: query,
                    excludeSelfAndChilds: item.id,
                    isGroup: true,
                    parentTypesOf: item.itemTypeId,
                  }),
                }),
              )
              .pipe(
                map((response) => response.items),
                catchError((error: unknown) => {
                  this.#toastService.handleError(error);
                  return of([]);
                }),
              );
          }),
        ),
      ),
    );

  protected readonly childsResource = rxResource({
    params: () => {
      if (this.canMove() === undefined) return undefined;
      return this.canMove() ? {id: this.item().id, page: this.#childrenPage()} : null;
    },
    stream: ({params: item}) =>
      item === null
        ? of(undefined)
        : this.#parentsApi.getItemParents(
            ItemParentsRequest.create({
              language: this.#languageService.language,
              fields: ItemParentFields.create({
                duplicateChild: ItemFields.create({nameHtml: true}),
                item: ItemFields.create({nameHtml: true, publicRoutes: true}),
              }),
              limit: 10,
              page: item.page,
              options: ItemParentListOptions.create({
                parentId: item.id,
              }),
              order: ItemParentsRequest.Order.AUTO,
            }),
          ),
  });

  protected readonly parentsResource = rxResource({
    params: () => {
      if (this.canMove() === undefined) return undefined;
      return this.canMove() ? {id: this.item().id, page: this.#parentsPage()} : null;
    },
    stream: ({params: item}) =>
      item === null
        ? of(undefined)
        : this.#parentsApi.getItemParents(
            ItemParentsRequest.create({
              language: this.#languageService.language,
              fields: ItemParentFields.create({
                duplicateParent: ItemFields.create({nameHtml: true}),
                parent: ItemFields.create({nameHtml: true, publicRoutes: true}),
              }),
              limit: 10,
              page: item.page,
              options: ItemParentListOptions.create({
                itemId: item.id,
              }),
              order: ItemParentsRequest.Order.AUTO,
            }),
          ),
  });

  protected readonly suggestionsResource = rxResource({
    params: () => {
      if (this.canMove() === undefined) return undefined;
      return this.canMove() && this.canHaveParents() && this.canHaveParentBrand() ? this.item() : null;
    },
    stream: ({params: item}) =>
      item === null
        ? of(undefined)
        : this.#itemsApi
            .list(
              ItemsRequest.create({
                fields: ItemFields.create({nameText: true}),
                language: this.#languageService.language,
                limit: 3,
                skipPaginator: true,
                options: ItemListOptions.create({
                  suggestionsTo: item.id,
                }),
              }),
            )
            .pipe(map((response) => response.items)),
  });

  protected readonly ItemParentType = ItemParentType;

  protected itemFormatter(x: Item | string) {
    return typeof x === 'string' ? x : x.nameText;
  }

  protected itemOnSelect(item: Item, e: NgbTypeaheadSelectItemEvent): void {
    e.preventDefault();
    // e.item is typed `any` by ng-bootstrap (a generic typeahead event) - itemsDataSource above
    // is the only source feeding this typeahead, and it resolves Item[], so the selected item is
    // always really an Item at runtime.
    const selected = e.item as Item;
    this.addParent(item, selected.id);
    this.itemQuery().value.set('');
  }

  protected addParent(item: Item, parentId: string) {
    if (this.busy()) return;
    void this.mutate(this.#parentsApi.createItemParent(item.id, parentId));
  }

  private async mutate(request: Observable<unknown>) {
    const item = this.item();
    this.busy.set(true);
    try {
      await firstValueFrom(request);
      if (this.item() === item) this.saved.emit();
    } catch (error: unknown) {
      this.#toastService.handleError(error);
    } finally {
      this.busy.set(false);
    }
  }

  protected deleteRelation(itemId: string, parentId: string) {
    if (this.busy()) return;
    void this.mutate(this.#parentsApi.deleteParent(itemId, parentId));
  }
}
