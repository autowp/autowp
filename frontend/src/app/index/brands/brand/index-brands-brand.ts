import type {TopBrandsListItem} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, computed, input} from '@angular/core';
import {NameCount} from '@utils/name-count/name-count';

import {BrandNewItems} from '../../../brands/new-items/brand-new-items';

@Component({
  selector: 'app-index-brands-brand',
  imports: [BrandNewItems, NameCount],
  templateUrl: './index-brands-brand.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class IndexBrandsBrand {
  readonly brand = input.required<TopBrandsListItem.AsProtobufJSON>();
  protected readonly popoverTitle = computed(() => {
    const name = this.brand().name;
    return $localize`New ${name} vehicles`;
  });
}
