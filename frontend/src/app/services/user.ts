import type {User, UserFields} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {inject, linkedSignal, Service, untracked} from '@angular/core';
import {AuthService} from '@services/auth-service';
import {UsersApi} from '@services/users-api';
import {catchError, defer, forkJoin, from, map, mergeMap, of, shareReplay, switchMap, tap, toArray} from 'rxjs';

// Ids per GetUsers call. Batches larger than this are split, so one page full of comments can't
// turn into a single request with an unbounded id list behind it.
const MAX_IDS_PER_REQUEST = 100;
const CACHE_LIMIT = 500;
const CACHE_TTL = 60_000;
interface CacheEntry {
  readonly expires: number;
  readonly result: Observable<null | User.AsProtobufJSON>;
}

export interface UserLookupOptions {
  /**
   * Send the signed-in user's token with the lookup.
   *
   * Off by default, which is what lets the SSR transfer cache hand the render's result to a
   * logged-in visitor instead of making the browser fetch every author again on hydration
   * (Angular refuses to cache a request carrying an Authorization header). The two answers differ
   * in exactly one way: an *admin* sees a deleted account's name and avatar, where everyone else
   * gets the bare stub - GetUsers takes no other branch on the caller unless fields like email or
   * lastIp are requested, which this service never does.
   *
   * Turn it on for moderation screens, where seeing deleted accounts is the point and the pages
   * are client-rendered anyway, so there is no transfer cache entry to lose.
   */
  authenticated?: boolean;
}

// Everything one lookup flavour needs: its own cache (the two flavours can resolve the same id
// differently) and its own batch in flight.
interface UserLookupLane {
  batch$: null | Observable<Map<string, User.AsProtobufJSON>>;
  batchIds: string[];
  batchIdSet: Set<string>;
  cache: Map<string, CacheEntry>;
}

function createLane(): UserLookupLane {
  return {batch$: null, batchIds: [], batchIdSet: new Set<string>(), cache: new Map<string, CacheEntry>()};
}

@Service()
export class UserService {
  readonly #usersApi = inject(UsersApi);

  readonly #auth = inject(AuthService);
  readonly #anonymous = createLane();
  readonly #authenticated = linkedSignal({
    source: () => [this.#auth.subject(), this.#auth.roles()],
    computation: () => createLane(),
  });

  invalidate(id: string): void {
    this.#anonymous.cache.delete(id);
    this.#authenticated().cache.delete(id);
  }

  /**
   * Resolves one user, coalescing every id requested in the same microtask into one GetUsers call.
   *
   * A rendered page asks for a user per comment, per thumbnail owner, per forum row - one
   * GetUser call each before this batched, and during SSR all of them land on the backend at once
   * (each one also costing an ip_ban lookup in the interceptor and a connection out of the bounded
   * pool). Resolves to null for an id the backend doesn't return, rather than erroring: a deleted
   * or stale author reference shouldn't take down the row that mentions it.
   */
  public getUser$(id: string | undefined, options?: UserLookupOptions): Observable<null | User.AsProtobufJSON> {
    if (!id || id === '0') {
      return of(null);
    }

    const authenticated = options?.authenticated ?? false;
    return defer(() => {
      const lane = authenticated ? untracked(this.#authenticated) : this.#anonymous;
      const result = this.#lookup(lane, id, authenticated);
      return authenticated
        ? result.pipe(map((user) => (lane === untracked(this.#authenticated) ? user : null)))
        : result;
    });
  }

  #lookup(lane: UserLookupLane, id: string, authenticated: boolean): Observable<null | User.AsProtobufJSON> {
    const cache = lane.cache;
    const cached = cache.get(id);
    cache.delete(id);
    const now = Date.now();
    if (cached && cached.expires > now) {
      cache.set(id, cached);
      return cached.result;
    }
    const forget = () => {
      if (cache.get(id)?.result === result) cache.delete(id);
    };
    const result = defer(() => this.#enqueue(lane, id, authenticated)).pipe(
      map((users) => users.get(id) ?? null),
      tap({
        next: (user) => {
          if (!user) forget();
        },
        error: forget,
      }),
      shareReplay({bufferSize: 1, refCount: false}),
    );
    if (cache.size >= CACHE_LIMIT) {
      const oldest = cache.keys().next();
      if (!oldest.done) cache.delete(oldest.value);
    }
    cache.set(id, {result, expires: now + CACHE_TTL});
    return result;
  }

  /**
   * Resolves many users at once, keyed by id. Ids the backend doesn't return are absent from the
   * map rather than an error - callers render "no user" for those (a comment thread with one
   * anonymous or deleted author still shows every other author).
   */
  public getUserMap$(ids: string[], options?: UserLookupOptions): Observable<Map<string, User.AsProtobufJSON>> {
    const unique = [...new Set(ids)];

    if (unique.length === 0) {
      return of(new Map<string, User.AsProtobufJSON>());
    }

    // Each getUser$ enqueues into the same batch, so this is still one request.
    return forkJoin(unique.map((id) => this.getUser$(id, options))).pipe(
      map((users) => {
        const result = new Map<string, User.AsProtobufJSON>();

        users.forEach((user, index) => {
          const id = unique[index];
          if (user && id) {
            result.set(id, user);
          }
        });

        return result;
      }),
    );
  }

  public getAuthorProfiles$(ids: string[]) {
    const lookups = [...new Set(ids)]
      .filter((id) => id && id !== '0')
      .map((id) =>
        this.getUser$(id).pipe(
          map((user) => ({id, user, failed: false})),
          catchError(() => of({id, user: null, failed: true})),
        ),
      );
    return (lookups.length ? forkJoin(lookups) : of([])).pipe(
      map((rows) => ({
        users: new Map(rows.flatMap(({id, user}) => (user ? [[id, user] as const] : []))),
        failed: rows.some(({failed}) => failed),
      })),
    );
  }

  public getByIdentity$(identity: string, fields: undefined | UserFields): Observable<null | User.AsProtobufJSON> {
    const result = /^user(\d+)$/.exec(identity);

    if (result?.[1]) {
      return this.#usersApi.lookup({fields: fields?.toObject(), userId: result[1]});
    }

    return this.#usersApi.lookup({fields: fields?.toObject(), identity});
  }

  #enqueue(lane: UserLookupLane, id: string, authenticated: boolean): Observable<Map<string, User.AsProtobufJSON>> {
    if (!lane.batchIdSet.has(id)) {
      lane.batchIdSet.add(id);
      lane.batchIds.push(id);
    }

    lane.batch$ ??= this.#scheduleBatch(lane, authenticated);

    return lane.batch$;
  }

  #scheduleBatch(lane: UserLookupLane, authenticated: boolean): Observable<Map<string, User.AsProtobufJSON>> {
    // A microtask, deliberately not a timer: it coalesces everything a single change-detection
    // pass asks for, while still being tracked as pending work by SSR's whenStable() - a
    // setTimeout-based delay ahead of the first HTTP call is exactly what stops being tracked
    // under zoneless change detection (see the note on Comments.dataResource).
    return from(Promise.resolve()).pipe(
      switchMap(() => {
        const ids = lane.batchIds;

        // Close this batch before the request goes out: ids asked for from here on open the next.
        lane.batchIds = [];
        lane.batchIdSet = new Set<string>();
        lane.batch$ = null;

        return this.#fetch$(ids, authenticated);
      }),
      shareReplay({bufferSize: 1, refCount: false}),
    );
  }

  #fetch$(ids: string[], authenticated: boolean): Observable<Map<string, User.AsProtobufJSON>> {
    const chunks: string[][] = [];
    for (let offset = 0; offset < ids.length; offset += MAX_IDS_PER_REQUEST) {
      chunks.push(ids.slice(offset, offset + MAX_IDS_PER_REQUEST));
    }

    if (chunks.length === 0) {
      return of(new Map<string, User.AsProtobufJSON>());
    }

    return from(chunks).pipe(
      mergeMap((chunk) => {
        // IDs bound the result. A limit would request a paginator and a COUNT.
        const query = {id: chunk};
        return authenticated ? this.#usersApi.users(query) : this.#usersApi.publicUsers(query);
      }, 4),
      toArray(),
      map((responses) => {
        const result = new Map<string, User.AsProtobufJSON>();

        for (const response of responses) {
          for (const user of response.items ?? []) {
            result.set(user.id, user);
          }
        }

        return result;
      }),
    );
  }
}
