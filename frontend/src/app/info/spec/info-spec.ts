import type {OnInit} from '@angular/core';
import type {SpecsItems} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {RouterLink} from '@angular/router';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {publicApiResource} from '@services/public-api-resource';
import {errorMessage} from 'app/api-error';

import {InfoSpecRow} from './row/info-spec-row';

@Component({
  selector: 'app-info-spec',
  imports: [RouterLink, InfoSpecRow],
  templateUrl: './info-spec.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class InfoSpec implements OnInit {
  readonly #pageEnv = inject(PageEnvService);
  protected readonly specsResource = publicApiResource<SpecsItems.AsProtobufJSON>(() => ({url: 'items/specs'}));

  protected readonly errorMessage = errorMessage;

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.INFO_SPEC});
  }
}
