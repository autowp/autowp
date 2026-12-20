import type {Item, Picture} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, input} from '@angular/core';
import {RouterLink} from '@angular/router';
import {ItemHeading} from '@utils/item-header/item-heading';
import {ItemLinks} from 'app/item/item-links';
import {RemarkModule} from 'ngx-remark';
@Component({
  selector: 'app-new-list-item',
  imports: [ItemLinks, ItemHeading, RouterLink, RemarkModule],
  templateUrl: './new-list-item.html',
  styleUrl: './new-list-item.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class NewListItem {
  readonly item = input.required<Item>();
  readonly pictures = input.required<Picture[]>();
  readonly totalPictures = input.required<number>();
  readonly date = input.required<string>();
}
