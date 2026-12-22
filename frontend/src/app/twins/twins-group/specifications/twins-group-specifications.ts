import {ChangeDetectionStrategy, Component, computed, effect, inject} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {DomSanitizer} from '@angular/platform-browser';
import {GetSpecificationsRequest} from '@grpc/spec.pb';
import {AttrsClient} from '@grpc/spec.pbsc';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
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
  readonly #attrsClient = inject(AttrsClient);
  readonly #sanitizer = inject(DomSanitizer);

  protected readonly groupData = inject(TwinsGroup).groupData;

  protected readonly htmlResource = rxResource({
    id: `twins-group-specifications-html-${this.groupData()?.id ?? ''}`,
    params: () => this.groupData()?.id,
    stream: ({params: id}) =>
      this.#attrsClient.getChildSpecifications(
        new GetSpecificationsRequest({itemId: id, language: this.#languageService.language}),
      ),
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
