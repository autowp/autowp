import type {PictureItem} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, effect, inject, input, signal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {disabled, form, FormField} from '@angular/forms/signals';
import {Code as StatusCode} from '@grpc/google/rpc/code.pb';
import {
  PictureFields,
  PictureItemListOptions,
  PictureItemsRequest,
  PictureListOptions,
  PicturesRequest,
} from '@grpc/spec.pb';
import {PicturesApi} from '@services/pictures-api';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {hasJsonStatus, notFoundError} from 'app/api-error';
import {ToastsService} from 'app/toasts/toasts.service';
import {firstValueFrom, of, switchMap} from 'rxjs';

import {APIPerspectiveService} from '../../../api/perspective/perspective.service';

@Component({
  selector: 'app-moder-pictures-perspective-picker',
  imports: [FormField, ResourceStatus],
  templateUrl: './moder-pictures-perspective-picker.html',
  styleUrl: './moder-pictures-perspective-picker.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerPicturesPerspectivePicker {
  readonly #perspectiveService = inject(APIPerspectiveService);

  readonly #client = inject(PicturesApi);
  readonly #toasts = inject(ToastsService);

  protected readonly perspectives = rxResource({stream: () => this.#perspectiveService.options$});

  readonly item = input.required<PictureItem>();
  protected readonly saving = signal(false);

  readonly #conflicted = signal<PictureItem | undefined>(undefined);
  protected readonly current = rxResource({
    params: () => (this.#conflicted() === this.item() ? this.item() : undefined),
    stream: ({params: item}) =>
      this.#client
        .getPicture(
          new PicturesRequest({
            options: new PictureListOptions({id: item.pictureId}),
            fields: new PictureFields({
              pictureItem: new PictureItemsRequest({
                options: new PictureItemListOptions({itemId: item.itemId, typeId: item.type}),
              }),
            }),
          }),
        )
        .pipe(
          switchMap((picture) => {
            const link = picture.pictureItems?.items?.find(
              (row) => row.itemId === item.itemId && row.type === item.type,
            );
            return link ? of(link.perspectiveId) : notFoundError();
          }),
        ),
  });

  readonly #selection = signal('0');
  protected readonly select = form(this.#selection, (path) => {
    disabled(path, {when: () => this.saving()});
  });

  constructor() {
    effect(() => {
      const item = this.item();
      if (this.#conflicted() === item && this.current.hasValue()) {
        item.perspectiveId = this.current.value();
        this.#conflicted.set(undefined);
      }
      this.#selection.set(String(item.perspectiveId));
    });
  }

  protected async change() {
    if (this.saving()) return;
    const item = this.item();
    const perspectiveId = Number(this.#selection());
    this.saving.set(true);
    try {
      await firstValueFrom(
        this.#client.updatePictureItem(item, {perspectiveId}, {expectedPerspectiveId: item.perspectiveId}),
      );
      item.perspectiveId = perspectiveId;
    } catch (error: unknown) {
      if (hasJsonStatus(error, StatusCode.ABORTED) && this.item() === item) this.#conflicted.set(item);
      this.#selection.set(String(this.item().perspectiveId));
      this.#toasts.handleError(error);
    } finally {
      this.saving.set(false);
    }
  }
}
