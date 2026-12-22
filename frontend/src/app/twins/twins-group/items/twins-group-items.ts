import {ChangeDetectionStrategy, Component, computed, effect, inject} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {
  CommentsType,
  ItemFields,
  ItemListOptions,
  ItemParentListOptions,
  ItemsRequest,
  PictureItemListOptions,
  PictureItemType,
  PictureListOptions,
  PicturesRequest,
  PictureStatus,
  PreviewPicturesRequest,
} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {RemarkModule} from 'ngx-remark';

import {Comments} from '../../../comments/comments/comments';
import {TwinsItem} from '../../item/twins-item';
import {TwinsGroup} from '../twins-group';
@Component({
  selector: 'app-twins-group-items',
  imports: [ResourceStatus, TwinsItem, Comments, RemarkModule],
  templateUrl: './twins-group-items.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TwinsGroupItems {
  readonly #pageEnv = inject(PageEnvService);
  readonly #languageService = inject(LanguageService);
  readonly #itemsClient = inject(ItemsClient);
  readonly #auth = inject(AuthService);

  protected readonly groupData = inject(TwinsGroup).groupData;

  // The list includes canEditSpecs, so keep anonymous SSR data separate from authenticated results.
  readonly #authenticated = this.#auth.authenticated;

  protected readonly childsResource = rxResource({
    id: `twins-group-items-childs-${this.groupData()?.id ?? ''}${this.#authenticated() ? '-auth' : ''}`,
    params: () => {
      const groupId = this.groupData()?.id;
      if (!groupId || this.#authenticated() === undefined) return undefined;
      return {authenticated: this.#authenticated(), groupId};
    },
    stream: ({params: {groupId}}) =>
      this.#itemsClient.list(
        new ItemsRequest({
          fields: new ItemFields({
            canEditSpecs: true,
            categories: new ItemsRequest({
              fields: new ItemFields({nameHtml: true}),
            }),
            description: true,
            design: true,
            engineVehicles: new ItemsRequest({
              fields: new ItemFields({nameHtml: true, route: true}),
            }),
            nameDefault: true,
            nameHtml: true,
            previewPictures: new PreviewPicturesRequest({
              perspectivePageId: 3,
              pictures: new PicturesRequest({
                options: new PictureListOptions({
                  pictureItem: new PictureItemListOptions({typeId: PictureItemType.PICTURE_ITEM_CONTENT}),
                  status: PictureStatus.PICTURE_STATUS_ACCEPTED,
                }),
              }),
            }),
          }),
          language: this.#languageService.language,
          limit: 500,
          options: new ItemListOptions({
            parent: new ItemParentListOptions({
              parentId: groupId,
            }),
          }),
          order: ItemsRequest.Order.AGE,
        }),
      ),
  });

  protected readonly CommentsType = CommentsType;

  protected readonly childsData = computed(() =>
    this.childsResource.hasValue() ? this.childsResource.value() : undefined,
  );

  constructor() {
    effect(() => {
      const group = this.groupData();
      if (group) {
        this.#pageEnv.set({
          pageId: PageId.TWINS_GROUP,
          title: group.nameText,
        });
      }
    });
  }
}
