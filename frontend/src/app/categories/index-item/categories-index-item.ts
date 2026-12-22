import type {Item} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, input} from '@angular/core';
import {RouterLink} from '@angular/router';

@Component({
  selector: 'app-categories-index-item',
  imports: [RouterLink],
  templateUrl: './categories-index-item.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: {class: 'card mb-4'},
})
export class CategoriesIndexItem {
  readonly item = input.required<Item>();
}
