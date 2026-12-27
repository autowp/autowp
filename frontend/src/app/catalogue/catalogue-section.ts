import type {Resource} from '@angular/core';
import type {Item, Pages} from '@grpc/spec.pb';
import type {CatalogueListItem} from '@utils/list-item/catalogue-item-card';

import {ChangeDetectionStrategy, Component, input} from '@angular/core';
import {RouterLink} from '@angular/router';
import {CatalogueItemCard} from '@utils/list-item/catalogue-item-card';
import {errorMessage} from 'app/api-error';

import {Paginator} from '../paginator/paginator/paginator';

@Component({
  selector: 'app-catalogue-section',
  imports: [RouterLink, Paginator, CatalogueItemCard],
  templateUrl: './catalogue-section.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CatalogueSection {
  readonly brandResource = input.required<Resource<Item | undefined>>();
  readonly dataResource =
    input.required<Resource<undefined | {items: CatalogueListItem[]; paginator: Pages | undefined}>>();
  readonly heading = input.required<string | undefined>();
  protected readonly errorMessage = errorMessage;
}
