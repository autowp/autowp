import {ChangeDetectionStrategy, Component, inject, input, output, signal} from '@angular/core';
import {form, FormField, submit, validate} from '@angular/forms/signals';
import {NgbActiveModal} from '@ng-bootstrap/ng-bootstrap';
import {PictureModerVoteService, validateVoteReason} from '@services/picture-moder-vote';
import {ToastsService} from 'app/toasts/toasts.service';
import {firstValueFrom} from 'rxjs';

@Component({
  selector: 'app-picture-moder-vote-modal',
  imports: [FormField],
  templateUrl: './picture-moder-vote-modal.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class PictureModerVoteModal {
  protected readonly activeModal = inject(NgbActiveModal);
  readonly #moderVoteService = inject(PictureModerVoteService);
  readonly #toastService = inject(ToastsService);

  readonly pictureId = input.required<string>();
  readonly vote = input.required<number>();
  readonly voted = output();

  readonly #model = signal({reason: '', save: false});
  protected readonly form = form(this.#model, (path) => {
    validate(path.reason, ({value}) => validateVoteReason(value()));
  });

  readonly pending = this.form().submitting;

  protected ok(): void {
    if (this.pending()) return;
    void submit(this.form, async () => {
      const vote = this.vote();
      const pictureId = this.pictureId();
      const value = this.#model();
      if (!pictureId || !vote) {
        this.activeModal.close();
        return;
      }
      try {
        await firstValueFrom(this.#moderVoteService.vote$(pictureId, vote, value.reason, value.save));
      } catch (error: unknown) {
        this.#toastService.handleError(error);
        return;
      }
      this.voted.emit();
      this.activeModal.close();
    });
  }
}
