import {ChangeDetectionStrategy, Component, computed, inject, signal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {UsersRequest} from '@grpc/spec.pb';
import {UsersClient} from '@grpc/spec.pbsc';
import {NgbActiveModal, NgbPagination} from '@ng-bootstrap/ng-bootstrap';
import {ResourceStatus} from '@utils/resource-status/resource-status';

import {UserLink} from '../../user/user/user-link';
@Component({
  selector: 'app-users-online',
  imports: [NgbPagination, ResourceStatus, UserLink],
  templateUrl: './users-online.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class UsersOnline {
  protected readonly activeModal = inject(NgbActiveModal);
  readonly #usersClient = inject(UsersClient);

  protected readonly page = signal(1);
  protected readonly pageSize = 100;
  protected readonly usersResource = rxResource({
    params: () => this.page(),
    stream: ({params: page}) =>
      this.#usersClient.getUsers(new UsersRequest({isOnline: true, limit: this.pageSize, page})),
  });
  protected readonly result = computed(() => (this.usersResource.hasValue() ? this.usersResource.value() : undefined));

  protected load() {
    this.usersResource.reload();
  }
}
