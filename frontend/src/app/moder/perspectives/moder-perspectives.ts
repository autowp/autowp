import type {OnInit} from '@angular/core';
import type {PerspectivePagesItems} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {RouterLink} from '@angular/router';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {publicApiResource} from '@services/public-api-resource';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {getPerspectiveTranslation} from '@utils/translations';

@Component({
  selector: 'app-moder-perspectives',
  imports: [ResourceStatus, RouterLink],
  templateUrl: './moder-perspectives.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerPerspectives implements OnInit {
  readonly #pageEnv = inject(PageEnvService);

  protected readonly pagesResource = publicApiResource<PerspectivePagesItems.AsProtobufJSON>(() => ({
    url: 'pictures/perspective-pages',
  }));

  ngOnInit(): void {
    this.#pageEnv.set({
      layout: {isAdminPage: true},
      pageId: PageId.MODER_PERSPECTIVES,
    });
  }

  protected getPerspectiveTranslation(id: string): string {
    return getPerspectiveTranslation(id);
  }
}
