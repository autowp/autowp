import {ChangeDetectionStrategy, Component, computed, effect, inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink, RouterLinkActive, RouterOutlet} from '@angular/router';
import {ItemFields, ItemRequest, ItemType} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {isNotFoundError, notFoundError} from 'app/grpc';
import {map, of, switchMap} from 'rxjs';

@Component({
  selector: 'app-twins-group',
  imports: [ResourceStatus, RouterLink, RouterLinkActive, RouterOutlet],
  templateUrl: './twins-group.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TwinsGroup {
  readonly #route = inject(ActivatedRoute);
  protected readonly pageEnv = inject(PageEnvService);
  readonly #notFound = inject(NotFoundService);
  readonly #itemsClient = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);

  readonly #groupID = toSignal(this.#route.paramMap.pipe(map((params) => params.get('group') ?? '')), {
    requireSync: true,
  });

  protected readonly groupResource = rxResource({
    // Seeds status as resolved from TransferState on hydration, avoiding a loading-state blink.
    // Suffixed with the group id read once at construction time - a static id would let a
    // second instance of this component, created by navigating away and to a different twins
    // group's page before Angular's whenStable() ever resolves, match TransferState's
    // still-present entry from the first group and seed itself with the wrong data.
    id: `twins-group-${this.#groupID()}`,
    params: () => this.#groupID(),
    stream: ({params: groupID}) => {
      if (!/^[1-9]\d{0,18}$/.test(groupID) || BigInt(groupID) > 9223372036854775807n) {
        return notFoundError();
      }
      return this.#itemsClient
        .item(
          new ItemRequest({
            fields: new ItemFields({
              acceptedPicturesCount: true,
              acceptedPicturesContentOnly: true,
              description: true,
              hasChildSpecs: true,
              nameHtml: true,
              nameText: true,
            }),
            id: groupID,
            language: this.#languageService.language,
          }),
        )
        .pipe(switchMap((item) => (item.itemTypeId === ItemType.ITEM_TYPE_TWINS ? of(item) : notFoundError())));
    },
  });

  readonly groupData = computed(() => (this.groupResource.hasValue() ? this.groupResource.value() : undefined));

  constructor() {
    effect(() => {
      if (isNotFoundError(this.groupResource.error())) {
        this.#notFound.report();
        return;
      }

      const group = this.groupData();
      if (group) {
        this.pageEnv.set({
          pageId: PageId.TWINS_GROUP,
          title: group.nameText,
        });
      }
    });
  }
}
