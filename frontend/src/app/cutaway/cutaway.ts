import type {OnInit} from '@angular/core';
import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, inject, input} from '@angular/core';
import {RouterLink} from '@angular/router';
import {PictureItemType} from '@grpc/spec.pb';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {pageNumber} from '@utils/route-param';
import {errorMessage} from 'app/api-error';

import {Paginator} from '../paginator/paginator/paginator';
import {perspectivePictures} from '../picture/perspective-pictures';
import {Thumbnail} from '../thumbnail/thumbnail/thumbnail';
import {CutawayNav} from './cutaway-nav';

@Component({
  selector: 'app-cutaway',
  imports: [RouterLink, CutawayNav, Paginator, Thumbnail],
  templateUrl: './cutaway.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Cutaway implements OnInit {
  readonly #pageEnv = inject(PageEnvService);
  readonly page = input<number, RouteParam>(1, {transform: pageNumber});

  protected readonly queryResource = perspectivePictures(this.page, {
    id: 'cutaway-page',
    limit: 12,
    perspectiveId: 9,
    typeId: PictureItemType.PICTURE_ITEM_CONTENT,
  });

  protected readonly errorMessage = errorMessage;

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.CUTAWAY});
  }
}
