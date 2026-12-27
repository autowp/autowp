import type {Design, Image, Item, Picture, User} from '@grpc/spec.pb';
import type {APIItemChildsCounts} from '@services/item';

import {ChangeDetectionStrategy, Component, computed, inject, input} from '@angular/core';
import {RouterLink} from '@angular/router';
import {ItemType} from '@grpc/spec.pb';
import {AuthService, Role} from '@services/auth-service';
import {RemarkModule} from 'ngx-remark';

import {UserLink} from '../../user/user/user-link';
import {ItemHeading} from '../item-header/item-heading';
export interface CatalogueListItem {
  acceptedPicturesCount: number | undefined;
  canEditSpecs: boolean | undefined;
  categories?: Item[] | undefined;
  childsCounts: APIItemChildsCounts | null;
  contributors?: User.AsProtobufJSON[];
  description: null | string;
  design: Design | undefined;
  details: {
    count: number;
    routerLink: string[];
  };
  engineVehicles?: Item[] | undefined;
  hasText: boolean;
  id: string;
  itemTypeId: ItemType;
  nameDefault: string;
  nameHtml: string;
  picturesRouterLink: null | string[];
  previewPictures: {
    largeFormat: boolean;
    pictures: CatalogueListItemPicture[];
  };
  produced: number | undefined;
  producedExactly: boolean | null;
  specsRouterLink: null | string[];
  twinsGroups?: Item[] | undefined;
}

interface CatalogueListItemPicture {
  picture: null | Picture;
  routerLink?: string[] | undefined;
  thumb?: Image | null | undefined;
}

// A missing path links directly to the picture instead of a contextual gallery.
export function cataloguePreviews(
  previews: Item['previewPictures'],
  path?: string[],
): CatalogueListItem['previewPictures'] {
  const largeFormat = !!previews?.largeFormat;
  const pictures = (previews?.pictures ?? []).map(({picture}, index): CatalogueListItemPicture => {
    if (!picture) return {picture: null, routerLink: path ? [] : undefined, thumb: null};
    return {
      picture,
      routerLink: [...(path ?? ['/picture']), picture.identity],
      thumb: largeFormat && index === 0 ? picture.thumbLarge : picture.thumbMedium,
    };
  });
  return {largeFormat, pictures};
}

@Component({
  selector: 'app-catalogue-list-item',
  imports: [ItemHeading, RouterLink, UserLink, RemarkModule],
  templateUrl: './catalogue-item-card.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CatalogueItemCard {
  readonly #auth = inject(AuthService);

  readonly item = input.required<CatalogueListItem>();

  protected readonly isModer = this.#auth.hasRole(Role.MODER);

  protected readonly havePhoto = computed(() => this.item().previewPictures.pictures.some(({picture}) => !!picture));

  protected readonly canHavePhoto = computed(() =>
    [
      ItemType.ITEM_TYPE_BRAND,
      ItemType.ITEM_TYPE_ENGINE,
      ItemType.ITEM_TYPE_FACTORY,
      ItemType.ITEM_TYPE_MUSEUM,
      ItemType.ITEM_TYPE_VEHICLE,
    ].includes(this.item().itemTypeId),
  );

  protected readonly thumbnailColClass = computed(() =>
    this.item().previewPictures.pictures.length === 3 ? 'col-sm-4' : 'col-6 col-lg-3',
  );

  protected readonly ItemType = ItemType;
}
