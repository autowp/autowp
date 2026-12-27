import type {BrandIcons, BrandsListItem} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, computed, input} from '@angular/core';
import {RouterLink} from '@angular/router';
import {NgbPopover} from '@ng-bootstrap/ng-bootstrap';

import {BrandNewItems} from '../new-items/brand-new-items';

@Component({
  selector: 'app-brands-item',
  imports: [BrandNewItems, RouterLink, NgbPopover],
  templateUrl: './brands-item.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class BrandsItem {
  readonly brand = input.required<BrandsListItem.AsProtobufJSON>();
  readonly icons = input<BrandIcons.AsProtobufJSON>();

  protected readonly cssClass = computed(() => this.brand().catname.replaceAll('.', '_'));
}
