import type {Item} from '@grpc/spec.pb';
import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, computed, DestroyRef, inject, input, signal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {ItemFields, ItemRequest, ItemType} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {AuthService, Role} from '@services/auth-service';
import {CatalogueDetailsApi} from '@services/catalogue-details-api';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {isNotFoundError} from 'app/grpc';
import {RemarkModule} from 'ngx-remark';
import {finalize, tap} from 'rxjs';

import {Login} from '../../login/login';
import {ToastsService} from '../../toasts/toasts.service';
import {CarsSpecificationsEditorEngine} from './engine/cars-specifications-editor-engine';
import {CarsSpecificationsEditorResult} from './result/cars-specifications-editor-result';
import {CarsSpecificationsEditorSpec} from './spec/cars-specifications-editor-spec';
@Component({
  selector: 'app-cars-specifications-editor',
  imports: [
    Login,
    ResourceStatus,
    RouterLink,
    CarsSpecificationsEditorEngine,
    CarsSpecificationsEditorSpec,
    CarsSpecificationsEditorResult,
    RemarkModule,
  ],
  templateUrl: './cars-specifications-editor.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CarsSpecificationsEditor {
  readonly #destroyRef = inject(DestroyRef);
  readonly #notFound = inject(NotFoundService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #toastService = inject(ToastsService);
  readonly #auth = inject(AuthService);
  readonly #details = inject(CatalogueDetailsApi);
  readonly #itemsClient = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);

  protected readonly refreshing = signal(false);
  protected readonly isModer = this.#auth.hasRole(Role.MODER);
  protected readonly isSpecsAdmin = this.#auth.hasRole(Role.ADMIN);
  readonly tab = input('info', {
    transform: (value: RouteParam) => (Array.isArray(value) ? value[0] : value) ?? 'info',
  });
  protected readonly authenticated = this.#auth.authenticated;
  protected readonly user = this.#auth.user;

  readonly itemId = input('', {
    // eslint-disable-next-line @angular-eslint/no-input-rename -- Preserve the public query parameter name.
    alias: 'item_id',
    transform: (value: RouteParam) => (Array.isArray(value) ? value[0] : value) ?? '',
  });
  protected readonly dataResource = rxResource({
    params: () => this.itemId(),
    stream: ({params: id}) =>
      this.#itemsClient
        .item(
          new ItemRequest({
            fields: new ItemFields({attrZoneId: true, nameHtml: true, nameText: true}),
            id,
            language: this.#languageService.language,
          }),
        )
        .pipe(
          tap({
            next: (item) => {
              this.#pageEnv.set({
                pageId: PageId.SPECIFICATIONS_EDITOR,
                title: $localize`Specs editor of ${item.nameText}`,
              });
            },
            error: (error: unknown) => {
              if (isNotFoundError(error)) this.#notFound.report();
            },
          }),
        ),
  });
  protected readonly data = computed(() => (this.dataResource.hasValue() ? this.dataResource.value() : undefined));

  protected readonly activeTab = computed(() => {
    const tab = this.tab();
    switch (tab) {
      case 'admin':
        return this.isSpecsAdmin() ? tab : 'info';
      case 'engine':
        return this.data()?.itemTypeId === ItemType.ITEM_TYPE_VEHICLE ? tab : 'info';
      case 'result':
      case 'spec':
        return tab;
      default:
        return 'info';
    }
  });

  protected readonly ItemType = ItemType;

  protected onEngineChanged() {
    this.dataResource.reload();
  }

  protected refreshInheritance(item: Item) {
    if (this.refreshing()) return;
    this.refreshing.set(true);
    this.#details
      .refreshInheritance(item.id)
      .pipe(
        finalize(() => {
          this.refreshing.set(false);
        }),
      )
      .subscribe({
        error: (response: unknown) => {
          this.#toastService.handleError(response);
        },
        next: () => {
          if (!this.#destroyRef.destroyed && this.itemId() === item.id) this.dataResource.reload();
        },
      });
  }
}
