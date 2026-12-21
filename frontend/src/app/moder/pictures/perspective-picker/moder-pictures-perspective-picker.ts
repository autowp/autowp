import {AsyncPipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, effect, inject, input, signal} from '@angular/core';
import {disabled, form, FormField} from '@angular/forms/signals';
import {PictureItem, UpdatePictureItemRequest} from '@grpc/spec.pb';
import {PicturesClient} from '@grpc/spec.pbsc';
import {FieldMask} from '@ngx-grpc/well-known-types';
import {getPerspectiveTranslation} from '@utils/translations';
import {ToastsService} from 'app/toasts/toasts.service';
import {firstValueFrom} from 'rxjs';

import {APIPerspectiveService} from '../../../api/perspective/perspective.service';

@Component({
  selector: 'app-moder-pictures-perspective-picker',
  imports: [FormField, AsyncPipe],
  templateUrl: './moder-pictures-perspective-picker.html',
  styleUrl: './moder-pictures-perspective-picker.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerPicturesPerspectivePicker {
  readonly #perspectiveService = inject(APIPerspectiveService);

  readonly #client = inject(PicturesClient);
  readonly #toasts = inject(ToastsService);

  protected readonly perspectives$ = this.#perspectiveService.getPerspectives$();

  readonly item = input.required<PictureItem>();
  protected readonly saving = signal(false);

  readonly #selection = signal('0');
  protected readonly select = form(this.#selection, (path) => {
    disabled(path, {when: () => this.saving()});
  });

  constructor() {
    effect(() => {
      this.#selection.set(`${this.item().perspectiveId}`);
    });
  }

  protected async change() {
    if (this.saving()) return;
    const item = this.item();
    const perspectiveId = Number(this.#selection());
    this.saving.set(true);
    try {
      await firstValueFrom(
        this.#client.updatePictureItem(
          new UpdatePictureItemRequest({
            pictureItem: new PictureItem({
              itemId: item.itemId,
              pictureId: item.pictureId,
              type: item.type,
              perspectiveId,
            }),
            updateMask: new FieldMask({paths: ['perspective_id']}),
          }),
        ),
      );
      item.perspectiveId = perspectiveId;
    } catch (error: unknown) {
      this.#selection.set(String(this.item().perspectiveId));
      this.#toasts.handleError(error);
    } finally {
      this.saving.set(false);
    }
  }

  protected getPerspectiveTranslation(id: string): string {
    return getPerspectiveTranslation(id);
  }
}
