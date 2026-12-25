import {ChangeDetectionStrategy, Component, computed, effect, inject, input, signal} from '@angular/core';
import {disabled, form, FormField, submit, validate} from '@angular/forms/signals';
import {NgbActiveModal} from '@ng-bootstrap/ng-bootstrap';
import {AuthService} from '@services/auth-service';
import {MessageService} from '@services/message';
import {firstValueFrom} from 'rxjs';

import {ToastsService} from '../../toasts/toasts.service';

@Component({
  selector: 'app-modal-message',
  imports: [FormField],
  templateUrl: './modal-message.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModalMessage {
  protected readonly activeModal = inject(NgbActiveModal);
  readonly #messageService = inject(MessageService);
  readonly #toastService = inject(ToastsService);

  readonly #auth = inject(AuthService);
  readonly #sender = this.#auth.account();
  readonly active = computed(() => !!this.#sender && this.#sender === this.#auth.account());
  readonly userId = input.required<string>();

  readonly #model = signal({text: ''});
  #attempt?: {id: string; text: string};
  protected readonly limit = 2000;
  protected readonly length = computed(() => Array.from(this.#model().text.trim()).length);
  protected readonly form = form(this.#model, (path) => {
    validate(path.text, () => {
      const length = this.length();
      if (!length) {
        return {kind: 'required'};
      }
      return length > this.limit ? {kind: 'tooLong'} : undefined;
    });
    disabled(path.text, {when: ({state}) => state.submitting()});
  });
  readonly submitting = computed(() => this.form().submitting());
  protected readonly sent = signal(false);

  constructor() {
    effect(() => {
      if (!this.active()) this.activeModal.dismiss();
    });
  }

  protected send() {
    if (!this.active() || this.submitting()) return;
    void submit(this.form, async () => {
      this.sent.set(false);

      const userId = this.userId();
      if (userId && this.active()) {
        try {
          const text = this.#model().text.trim();
          if (this.#attempt?.text !== text) this.#attempt = {text, id: crypto.randomUUID()};
          await firstValueFrom(this.#messageService.send$(userId, text, this.#attempt.id));

          if (!this.active()) return;
          this.sent.set(true);
          this.form().reset({text: ''});

          this.activeModal.close();

          this.#toastService.success('Ok');
        } catch (error: unknown) {
          if (this.active()) this.#toastService.handleError(error);
        }
      }
    });
  }

  protected keypress() {
    this.sent.set(false);
  }
}
