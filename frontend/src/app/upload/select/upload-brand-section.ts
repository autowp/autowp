import type {ItemListOptions} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, inject, input, signal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {ItemChildren} from '@services/item-children';
import {ResourceStatus} from '@utils/resource-status/resource-status';

import {UploadSelectTreeItem} from './tree-item/upload-select-tree-item';

@Component({
  selector: 'app-upload-brand-section',
  imports: [ResourceStatus, UploadSelectTreeItem],
  templateUrl: './upload-brand-section.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class UploadBrandSection {
  readonly #children = inject(ItemChildren);
  readonly brandId = input.required<string>();
  readonly showEmpty = input(false);
  readonly filter = input.required<ItemListOptions>();
  protected readonly page = signal(1);
  protected readonly children = rxResource({
    params: () => ({id: this.brandId(), page: this.page(), filter: this.filter()}),
    stream: ({params}) => this.#children.page(params.id, params.page, params.filter),
  });
}
