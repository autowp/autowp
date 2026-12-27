import type {GetSpecificationsResponse} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, computed, effect, inject} from '@angular/core';
import {DomSanitizer} from '@angular/platform-browser';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {publicApiResource} from '@services/public-api-resource';
import {ResourceStatus} from '@utils/resource-status/resource-status';

import {TwinsGroup} from '../twins-group';

@Component({
  selector: 'app-twins-group-specifications',
  imports: [ResourceStatus],
  templateUrl: './twins-group-specifications.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TwinsGroupSpecifications {
  readonly #pageEnv = inject(PageEnvService);
  readonly #languageService = inject(LanguageService);
  readonly #sanitizer = inject(DomSanitizer);

  protected readonly groupData = inject(TwinsGroup).groupData;

  protected readonly htmlResource = publicApiResource<GetSpecificationsResponse.AsProtobufJSON>(() => {
    const id = this.groupData()?.id;
    return id
      ? {
          url: `items/${encodeURIComponent(id)}/child-specifications`,
          params: {language: this.#languageService.language},
        }
      : undefined;
  });

  protected readonly html = computed(() => {
    if (!this.htmlResource.hasValue()) {
      return null;
    }

    const response = this.htmlResource.value();

    // eslint-disable-next-line sonarjs/no-angular-bypass-sanitization -- Preserve the specification table markup rendered by the backend.
    return this.#sanitizer.bypassSecurityTrustHtml(response.html);
  });

  constructor() {
    effect(() => {
      const group = this.groupData();
      if (!group) return;
      this.#pageEnv.set({
        pageId: PageId.TWINS_GROUP_SPECIFICATIONS,
        title: $localize`Specifications of ${group.nameText}`,
      });
    });
  }
}
