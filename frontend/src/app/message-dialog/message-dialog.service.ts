import {inject, Service} from '@angular/core';
import {NgbModal} from '@ng-bootstrap/ng-bootstrap';
import {getModalComponentRef} from '@utils/modal-component-ref';

import {ModalMessage} from './modal-message/modal-message';

@Service()
export class MessageDialogService {
  readonly #modalService = inject(NgbModal);

  public showDialog(userId: string) {
    const modalRef = this.#modalService.open(ModalMessage, {
      beforeDismiss: (): boolean => !componentRef.instance.active() || !componentRef.instance.submitting(),
      centered: true,
      size: 'lg',
    });
    const componentRef = getModalComponentRef<ModalMessage>(modalRef);
    componentRef.setInput('userId', userId);
  }
}
