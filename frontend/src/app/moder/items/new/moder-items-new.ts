import type {InvalidParams} from '@utils/invalid-params.pipe';
import type {Observable} from 'rxjs';

import {AsyncPipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, inject, signal} from '@angular/core';
import {ActivatedRoute, Router, RouterLink} from '@angular/router';
import {GetItemVehicleTypesRequest, Item, ItemFields, ItemParent, ItemRequest, ItemType} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {GrpcStatusEvent} from '@ngx-grpc/common';
import {ItemService} from '@services/item';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {browserWindow} from '@utils/browser-window';
import {numericEnumValue} from '@utils/numeric-enum-value';
import {getItemTypeTranslation} from '@utils/translations';
import {
  catchError,
  combineLatest,
  distinctUntilChanged,
  EMPTY,
  finalize,
  forkJoin,
  map,
  of,
  shareReplay,
  switchMap,
  take,
  tap,
} from 'rxjs';

import type {ItemMetaFormResult, ParentIsConcept} from '../item-meta-form/item-meta-form';

import {extractFieldViolations, fieldViolations2InvalidParams} from '../../../grpc';
import {ToastsService} from '../../../toasts/toasts.service';
import {ItemMetaForm, itemMetaFormResultsToAPIItem} from '../item-meta-form/item-meta-form';

@Component({
  selector: 'app-moder-items-new',
  imports: [RouterLink, AsyncPipe, ItemMetaForm],
  templateUrl: './moder-items-new.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerItemsNew {
  readonly #itemService = inject(ItemService);
  readonly #router = inject(Router);
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #toastService = inject(ToastsService);
  readonly #itemsClient = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);
  readonly #window = browserWindow();

  protected readonly invalidParams = signal<InvalidParams>({});
  protected readonly sending = signal(false);

  readonly #itemTypeID$ = this.#route.queryParamMap.pipe(
    map((params) =>
      numericEnumValue(ItemType, Number.parseInt(params.get('item_type_id') ?? '', 10), ItemType.ITEM_TYPE_UNKNOWN),
    ),
    distinctUntilChanged(),
    shareReplay({bufferSize: 1, refCount: false}),
    tap((itemTypeID) => {
      this.#pageEnv.set({
        layout: {isAdminPage: true},
        pageId: PageId.MODER_ITEM_NEW,
        title: getItemTypeTranslation(itemTypeID, 'new-item'),
      });
    }),
  );

  protected readonly itemType$ = this.#itemTypeID$.pipe(
    map((itemTypeID) => getItemTypeTranslation(itemTypeID, 'new-item')),
  );

  protected readonly item$: Observable<Item> = this.#itemTypeID$.pipe(
    map(
      (itemTypeID) =>
        new Item({
          isConceptInherit: [ItemType.ITEM_TYPE_ENGINE, ItemType.ITEM_TYPE_VEHICLE].includes(itemTypeID),
          itemTypeId: itemTypeID,
        }),
    ),
    shareReplay({bufferSize: 1, refCount: false}),
  );

  readonly #parentID$: Observable<string> = this.#route.queryParamMap.pipe(
    map((params) => params.get('parent_id') ?? ''),
    distinctUntilChanged(),
  );

  protected readonly parent$: Observable<Item | null> = this.#parentID$.pipe(
    switchMap((parentID) => {
      if (!parentID) {
        return of(null);
      }

      return this.#itemsClient.item(
        new ItemRequest({
          fields: new ItemFields({nameHtml: true}),
          id: parentID,
          language: this.#languageService.language,
        }),
      );
    }),
    shareReplay({bufferSize: 1, refCount: false}),
  );

  readonly #vehicleTypeIDs$: Observable<string[]> = this.parent$.pipe(
    switchMap((item) => {
      if (item && [ItemType.ITEM_TYPE_TWINS, ItemType.ITEM_TYPE_VEHICLE].includes(item.itemTypeId)) {
        return this.#itemsClient
          .getItemVehicleTypes(
            new GetItemVehicleTypesRequest({
              itemId: item.id,
            }),
          )
          .pipe(map((response) => (response.items ?? []).map((row) => row.vehicleTypeId)));
      }
      return of([] as string[]);
    }),
  );

  protected readonly formParams$: Observable<{
    item: Item;
    parentIsConcept: ParentIsConcept;
    vehicleTypeIDs: string[];
  }> = combineLatest([this.item$, this.parent$, this.#vehicleTypeIDs$]).pipe(
    map(([item, parent, vehicleTypeIDs]) => ({
      item,
      parentIsConcept: {isConcept: parent ? parent.isConcept : false},
      vehicleTypeIDs,
    })),
  );

  protected submit(itemTypeID: ItemType, event: ItemMetaFormResult) {
    if (this.sending()) {
      return;
    }

    this.sending.set(true);
    this.invalidParams.set({});

    const newItem = itemMetaFormResultsToAPIItem(event);
    newItem.itemTypeId = itemTypeID;

    this.#itemsClient
      .createItem(newItem)
      .pipe(
        catchError((response: unknown) => {
          if (response instanceof GrpcStatusEvent) {
            const fieldViolations = extractFieldViolations(response);
            this.invalidParams.set(fieldViolations2InvalidParams(fieldViolations));
            if (fieldViolations.length === 0) {
              this.#toastService.handleError(response);
            }
          } else {
            this.#toastService.handleError(response);
          }
          return EMPTY;
        }),
        switchMap(({id}) => this.#itemsClient.item(new ItemRequest({id}))),
        switchMap((item) => {
          const pipes: Observable<null>[] = [
            this.parent$.pipe(
              take(1),
              switchMap((parent) =>
                parent
                  ? this.#itemsClient
                      .createItemParent(
                        new ItemParent({
                          itemId: item.id,
                          parentId: parent.id,
                        }),
                      )
                      .pipe(map(() => null))
                  : of(null),
              ),
            ),
          ];
          if ([ItemType.ITEM_TYPE_TWINS, ItemType.ITEM_TYPE_VEHICLE].includes(itemTypeID)) {
            pipes.push(this.#itemService.setItemVehicleTypes$(item.id, event.vehicle_type_id).pipe(map(() => null)));
          }

          return forkJoin(pipes).pipe(
            tap(() => {
              this.#window?.localStorage.setItem('last_item', item.id);
              void this.#router.navigate(['/moder/items/item', item.id]);
            }),
          );
        }),
        // Covers both outcomes without duplicating the reset in the error/complete branches
        // below - success navigates away so this doesn't visibly re-enable the button then, it
        // just also doesn't leave `sending` stuck true for a component that's about to be
        // destroyed anyway.
        finalize(() => {
          this.sending.set(false);
        }),
      )
      .subscribe({
        // The item itself was already created by this point (createItem succeeded above) - a
        // failure here is in the follow-up parent/vehicle-type linking or the navigate, so there's
        // nothing to undo, just surface it instead of silently not-navigating.
        error: (error: unknown) => {
          this.#toastService.handleError(error);
        },
      });
  }
}
