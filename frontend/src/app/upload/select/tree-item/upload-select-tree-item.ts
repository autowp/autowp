import type {ItemParent} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, inject, input, linkedSignal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {ItemParentType} from '@grpc/spec.pb';
import {ResourceStatus} from '@utils/resource-status/resource-status';

import {UploadChildren} from '../upload-children';

@Component({
  selector: 'app-upload-select-tree-item',
  imports: [RouterLink, ResourceStatus],
  templateUrl: './upload-select-tree-item.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class UploadSelectTreeItem {
  readonly #children = inject(UploadChildren);
  readonly item = input.required<ItemParent>();

  protected readonly expanded = linkedSignal({
    source: () => this.item().itemId,
    computation: (): boolean | undefined => undefined, // First expansion starts the request.
  });
  protected readonly childsResource = rxResource({
    params: () => (this.expanded() !== undefined && this.item().item?.childsCount ? this.item().itemId : undefined),
    stream: ({params: parentId}) => this.#children.list(parentId),
  });
  protected readonly ItemParentType = ItemParentType;

  protected toggle(): void {
    this.expanded.update((open) => !open);
  }
}
