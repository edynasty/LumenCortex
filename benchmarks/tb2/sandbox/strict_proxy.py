"""Formal-only strict transport over the existing Admission and TraceCapture APIs.

Historical proxy/application remains untouched. Every raw byte is persisted before
being forwarded; the final response chunk is held until trace finalization succeeds.
"""
import asyncio
import os
import json
from pathlib import Path
import time
import uuid
from aiohttp import web
from bench002_proxy import Admission, _validate_payload, _UsageTap, _extract_usage
from trace_capture import TraceCapture


class IntegrityError(OSError):
    pass


class FormalAdmission(Admission):
    def __init__(self, config, journal, *, ledger, fatal):
        self.ledger = ledger
        self.fatal = fatal
        self.integrity_failed = False
        self.registration_complete = False
        super().__init__(config, journal)

    def _append(self, row):
        try:
            return super()._append(row)
        except OSError as exc:
            self.fail_integrity(row.get('trial'), 'admission_journal')
            raise IntegrityError('Admission journal persistence failed') from exc

    def bind_trials(self, bindings):
        if self.registration_complete:
            raise ValueError('Trial registrations already sealed')
        trials, slots = zip(*bindings) if bindings else ((), ())
        if not bindings or len(set(trials)) != len(trials) or len(set(slots)) != len(slots):
            raise ValueError('duplicate or empty Trial/Slot registration')
        if any(t in self._trials for t in trials):
            raise ValueError('duplicate Trial registration')
        try:
            for trial, slot in bindings:
                if not super().register_trial(trial, 'development'):
                    raise ValueError('Admission refused Trial registration')
                self.ledger.append('trial_registered', slot, trial, status='REGISTERED')
            self.registration_complete = True
        except BaseException:
            self.fail_integrity(None, 'registration')
            raise

    def register_trial(self, trial_id, stage):
        # Canonical execution must register through the complete, one-to-one batch.
        raise ValueError('use bind_trials for complete Slot registration')

    def healthy(self):
        if self.integrity_failed or self.ledger.failed:
            raise IntegrityError('formal evidence persistence failed')

    def fail_integrity(self, trial, phase):
        if self.integrity_failed:
            return
        self.integrity_failed = True
        if not self.ledger.failed:
            try:
                self.ledger.append('integrity_failure', self.ledger.bindings.get(trial), trial,
                                   status='INVALID', phase=phase)
            except BaseException:
                pass
        self.fatal(trial, phase)

    def trace_for(self, trial_id):
        self.healthy()
        if trial_id not in self._trials:
            raise ValueError('unknown Trial')
        if trial_id not in self._traces:
            try:
                path = Path(self.trace_dir) / trial_id
                path.mkdir(parents=True, exist_ok=False)
                self._traces[trial_id] = TraceCapture(path, trial_id)
            except BaseException:
                self.fail_integrity(trial_id, 'trace_initialization')
                raise
        return self._traces[trial_id]

    def check_capture(self, capture, trial, phase):
        self.healthy()
        if capture.incomplete:
            self.fail_integrity(trial, phase)
            raise IntegrityError('raw trace write failed')


def application(admission, session, upstream, api_key):
    """A single chat endpoint; no CONNECT, arbitrary routing or automatic retry."""
    from urllib.parse import urlsplit
    parsed = urlsplit(upstream)
    if parsed.scheme not in ('http', 'https') or not parsed.hostname or parsed.username or parsed.password or parsed.query or parsed.fragment:
        raise ValueError('invalid fixed upstream route')
    target = upstream.rstrip('/')
    if not target.endswith('/chat/completions'):
        target += '/chat/completions' if target.endswith('/v1') else '/v1/chat/completions'

    async def handler(request):
        trial = request.headers.get('X-Bench-Trial', '')
        slot = admission.ledger.bindings.get(trial)
        if (request.query_string or request.headers.get('X-Bench-Run') != admission.run_id
                or not admission.registration_complete or slot is None
                or not admission.trial_active(trial)
                or request.headers.get('X-Exp-Tag', trial) != trial):
            return web.json_response({'error':'unregistered Trial or mismatched Run'}, status=403)
        try:
            admission.healthy()
            admission.check_authorized()
        except Exception:
            return web.json_response({'error':'formal dispatch stopped'}, status=503)
        body = await request.read()
        try:
            document = json.loads(body)
        except (ValueError, UnicodeDecodeError):
            return web.json_response({'error':'invalid JSON'}, status=400)
        reason = _validate_payload(admission, document)
        if reason:
            return web.json_response({'error':reason}, status=400)
        rid = uuid.uuid4().hex
        started = time.time()
        capture = attempt = backend = response = None
        tap = _UsageTap('')
        status = None
        forwarded = received = 0
        upstream_id = client_id = None
        outcome = 'interrupted'
        async with admission.slots:
            try:
                admission.healthy()
                verdict = await admission.admit(trial, rid, 0)
                if not verdict['ok']:
                    return web.json_response({'error':verdict['reason']}, status=403)
                capture = admission.trace_for(trial)
                attempt = capture.begin(rid, body, endpoint='/v1/chat/completions', document=document)
                admission.check_capture(capture, trial, 'request_persistence')
                try:
                    directory = os.open(capture.path/'blobs/sha256', os.O_RDONLY)
                    try:
                        os.fsync(directory)
                    finally:
                        os.close(directory)
                except OSError as exc:
                    admission.fail_integrity(trial, 'request_directory_fsync')
                    raise IntegrityError('request blob directory fsync failed') from exc
                admission.ledger.append('request_start', slot, trial, rid, status='ADMITTED',
                    trace_reference=str(capture.path), request_reference=attempt.request_ref,
                    model=document.get('model'), provider='UNKNOWN', route='UNKNOWN', checkpoint='UNKNOWN')
                # No upstream call until request blob, trace and ledger are durable.
                admission.healthy()
                backend = await session.request('POST', target, data=body,
                    headers={'Authorization':'Bearer '+api_key, 'Content-Type':'application/json',
                             'Accept-Encoding':'identity', 'X-Client-Request-ID':rid}, allow_redirects=False)
                status = backend.status
                upstream_id = backend.headers.get('X-Request-ID')
                client_id = backend.headers.get('X-Client-Request-ID')
                attempt.headers(status, backend.headers)
                admission.check_capture(capture, trial, 'response_headers')
                tap = _UsageTap(backend.headers.get('Content-Type',''))
                response = web.StreamResponse(status=status, headers={
                    'Content-Type':backend.headers.get('Content-Type','application/octet-stream'),
                    'X-Bench-Request-ID':rid})
                await response.prepare(request)
                pending = b''
                async for chunk in backend.content.iter_any():
                    received += len(chunk)
                    attempt.chunk(chunk)
                    admission.check_capture(capture, trial, 'response_chunk')
                    try:
                        attempt._stream_file.flush()
                        os.fsync(attempt._stream_file.fileno())
                    except OSError as exc:
                        admission.fail_integrity(trial, 'chunk_fsync')
                        raise IntegrityError('raw stream fsync failed') from exc
                    tap.feed(chunk)
                    pending += chunk
                    # Keep a terminal-frame tail across arbitrary HTTP chunking.
                    # Once [DONE] is observed, no terminal bytes leave before seal.
                    if not tap.done and len(pending) > 128:
                        visible, pending = pending[:-128], pending[-128:]
                        await response.write(visible)
                        forwarded += len(visible)
                attempt.end_of_stream()
                summary = attempt.close()
                if not summary.get('complete') or summary.get('capture_error'):
                    admission.fail_integrity(trial, 'trace_finalization')
                    raise IntegrityError('incomplete raw trace')
                admission.check_capture(capture, trial, 'trace_finalization')
                tap.finish()
                admission.ledger.append('request_end', slot, trial, rid, status='CAPTURED',
                    trace_reference=str(capture.path/'attempts'/f'{rid}.json'),
                    provider='UNKNOWN', route='UNKNOWN', checkpoint='UNKNOWN', upstream_request_id=upstream_id,
                    client_request_id=client_id, response_id=tap.response_id, usage=tap.usage,
                    provider_status=status, wall_seconds=time.time()-started)
                admission.healthy()
                if pending:
                    await response.write(pending)
                    forwarded += len(pending)
                await response.write_eof()
                outcome = 'ok'
                return response
            except BaseException as exc:
                persistence_error = admission.integrity_failed or isinstance(exc, IntegrityError) or admission.ledger.failed or (capture is not None and capture.incomplete)
                if persistence_error:
                    admission.fail_integrity(trial, 'request_transport')
                if attempt is not None and not attempt.closed:
                    attempt.close(error_type='integrity_failure' if persistence_error else type(exc).__name__)
                    if capture.incomplete:
                        admission.fail_integrity(trial, 'error_finalization')
                if not admission.ledger.failed:
                    try:
                        admission.ledger.append('request_interrupted', slot, trial, rid,
                            status='INVALID' if persistence_error else 'INTERRUPTED',
                            trace_reference=str(capture.path) if capture else None,
                            error_type=type(exc).__name__, provider_status=status,
                            wall_seconds=time.time()-started)
                    except OSError:
                        admission.fail_integrity(trial, 'interruption_ledger')
                if response is not None and response.prepared:
                    if request.transport is not None:
                        request.transport.close()
                    raise
                if isinstance(exc, asyncio.CancelledError):
                    raise
                return web.json_response({'error':'evidence integrity failure' if persistence_error else 'upstream failure'},status=503 if persistence_error else 502)
            finally:
                if backend is not None:
                    backend.close()
                admission.finish(rid)
                # Existing accounting, without interpreting private model reasoning.
                if not admission.ledger.failed:
                    _extract_usage(admission,trial,'development',rid,'',0,started,status,tap,
                        upstream_id,client_id,tap.response_id,outcome,received,forwarded,(time.time()-started)*1000)
    app = web.Application(client_max_size=64*1024*1024)
    app.router.add_post('/v1/chat/completions', handler)
    return app
