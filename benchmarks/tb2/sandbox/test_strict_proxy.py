import asyncio
import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch
from aiohttp import ClientSession, web
from ledger import Ledger, inspect
from pipeline import workspace_root
# Workspace package is external intentionally: reuse, don't copy historical modules.
WORKSPACE=workspace_root()
sys.path.insert(0,str(WORKSPACE/'bench'))
from strict_proxy import FormalAdmission, application
from trace_capture import TraceCapture


class StrictTests(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        self.tmp=tempfile.TemporaryDirectory();self.root=Path(self.tmp.name)
        self.ledger=Ledger(self.root/'ledger','run')
        self.fatal=[];self.calls=0
        self.admission=FormalAdmission({'run_id':'run','model':'local','uncapped':True,'max_output_tokens':None,
            'max_inflight':1,'trace_dir':str(self.root/'trace')},self.root/'admission',ledger=self.ledger,fatal=lambda *a:self.fatal.append(a))
        self.admission.bind_trials([('trial','slot')])
        async def fake(request):
            self.calls+=1;await request.read()
            if getattr(self, 'stall_first', False) and self.calls == 1:
                await self.release_stall.wait()
            return web.Response(body=b'data: {"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}\n\ndata: [DONE]\n\n',content_type='text/event-stream')
        app=web.Application();app.router.add_post('/v1/chat/completions',fake)
        self.fr=web.AppRunner(app);await self.fr.setup();site=web.TCPSite(self.fr,'127.0.0.1',0);await site.start()
        port=site._server.sockets[0].getsockname()[1]
        self.session=ClientSession()
        self.pr=web.AppRunner(application(self.admission,self.session,f'http://127.0.0.1:{port}','not-a-real-key'), handler_cancellation=True)
        await self.pr.setup();site=web.TCPSite(self.pr,'127.0.0.1',0);await site.start()
        self.url=f'http://127.0.0.1:{site._server.sockets[0].getsockname()[1]}/v1/chat/completions'

    async def asyncTearDown(self):
        await self.pr.cleanup();await self.fr.cleanup();await self.session.close()
        self.admission.close();self.ledger.close();self.tmp.cleanup()

    async def request(self):
        async with self.session.post(self.url,headers={'X-Bench-Run':'run','X-Bench-Trial':'trial'},json={'model':'local','stream':True,'messages':[{'role':'user','content':'synthetic'}]}) as response:
            return response.status,await response.read()

    async def test_request_blob_failure_blocks_upstream_and_later_requests(self):
        with patch.object(TraceCapture,'store_blob',side_effect=OSError('disk full')):
            self.assertEqual((await self.request())[0],503)
        self.assertEqual((await self.request())[0],503)
        self.assertEqual(self.calls,0);self.assertTrue(self.fatal)
        self.assertTrue(inspect(self.ledger.path)['integrity_anomalies'])

    async def test_trace_initialization_failure_blocks_upstream(self):
        with patch('strict_proxy.TraceCapture',side_effect=OSError('cannot open trace')):
            self.assertEqual((await self.request())[0],503)
        self.assertEqual(self.calls,0);self.assertTrue(self.admission.integrity_failed)

    async def test_ledger_write_failure_blocks_upstream(self):
        original=self.ledger.append
        def fail(event,*args,**kwargs):
            if event=='request_start':
                self.ledger.failed=True
                raise OSError('ledger disk full')
            return original(event,*args,**kwargs)
        with patch.object(self.ledger,'append',side_effect=fail):
            self.assertEqual((await self.request())[0],503)
        self.assertEqual(self.calls,0);self.assertTrue(self.fatal)

    async def test_midstream_trace_failure_aborts_response_and_future_dispatch(self):
        from trace_capture import CaptureAttempt
        def fail(attempt,data):
            attempt.capture._fail('injected-chunk',OSError('disk full'))
        with patch.object(CaptureAttempt,'chunk',fail):
            with self.assertRaises(Exception):await self.request()
        self.assertEqual(self.calls,1)
        self.assertEqual((await self.request())[0],503)
        self.assertEqual(self.calls,1);self.assertTrue(self.fatal)

    async def test_final_trace_seal_failure_withholds_completion(self):
        from trace_capture import CaptureAttempt
        original=CaptureAttempt.close
        def fail(attempt,*args,**kwargs):
            summary=original(attempt,*args,**kwargs)
            return {**summary,'complete':False,'capture_error':'injected final seal failure'}
        with patch.object(CaptureAttempt,'close',fail):
            with self.assertRaises(Exception):await self.request()
        self.assertEqual(self.calls,1)
        self.assertEqual((await self.request())[0],503)
        self.assertTrue(self.fatal)

    async def test_disconnected_stalled_request_releases_only_slot(self):
        self.stall_first=True
        self.release_stall=asyncio.Event()
        task=asyncio.create_task(self.request())
        try:
            async with asyncio.timeout(3):
                while self.calls != 1:
                    await asyncio.sleep(0.01)
            task.cancel()
            with self.assertRaises(asyncio.CancelledError):await task
            async with asyncio.timeout(3):
                while self.admission.slots.locked():
                    await asyncio.sleep(0.01)
                status,body=await self.request()
            self.assertEqual(status,200)
            self.assertEqual(self.calls,2)
            events=[json.loads(line) for line in self.ledger.path.read_text().splitlines()]
            self.assertTrue(any(e['event_type']=='request_interrupted' for e in events))
        finally:
            self.release_stall.set()

    async def test_duplicate_registration_and_unknown_request_do_not_forward(self):
        with self.assertRaises(ValueError):self.admission.bind_trials([('trial','slot')])
        async with self.session.post(self.url,headers={'X-Bench-Run':'run','X-Bench-Trial':'other'},json={'model':'local'}) as r:
            self.assertEqual(r.status,403)
        self.assertEqual(self.calls,0)


if __name__=='__main__':unittest.main()
