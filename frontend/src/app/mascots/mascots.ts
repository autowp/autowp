import type {OnInit} from '@angular/core';
import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, inject, input} from '@angular/core';
import {RouterLink} from '@angular/router';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {errorMessage} from 'app/grpc';

import {Paginator} from '../paginator/paginator/paginator';
import {perspectivePictures} from '../picture/perspective-pictures';
import {Thumbnail} from '../thumbnail/thumbnail/thumbnail';

@Component({
  selector: 'app-mascots',
  imports: [RouterLink, Paginator, Thumbnail],
  templateUrl: './mascots.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Mascots implements OnInit {
  readonly #pageEnv = inject(PageEnvService);
  readonly page = input(Number.NaN, {
    transform: (value: RouteParam) => Number.parseInt((Array.isArray(value) ? value[0] : value) ?? '', 10),
  });

  protected readonly dataResource = perspectivePictures(this.page, {id: 'mascots-page', limit: 12, perspectiveId: 23});

  protected readonly errorMessage = errorMessage;

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.GALLERIES});
  }
}
