"""Agent listeners relaunched for the Verifier phase never carry the Agent-phase package env."""
from types import SimpleNamespace
import unittest
from unittest.mock import AsyncMock, patch

from secure_docker import PACKAGE_EXEC_ENV, SecureDocker


class RelaunchEnvTests(unittest.IsolatedAsyncioTestCase):
    async def test_package_env_dropped_other_env_kept(self):
        env = dict(PACKAGE_EXEC_ENV, PATH='/usr/bin:/bin', APP_MODE='prod',
                   SSL_CERT_FILE='/opt/app/own-ca.pem', LISTEN_FDS='3')
        docker = object.__new__(SecureDocker)
        docker._snapshot_image = 'snap'
        docker._services = [{'pid': 7, 'ports': [8000], 'uid': 0, 'gid': 0, 'cwd': '/app',
                             'argv': ['python3', '-m', 'http.server', '8000'], 'exe': '/usr/local/bin/python3', 'env': env}]
        scripts = []

        async def compose(args):
            return SimpleNamespace(stdout='cid\n')

        async def inspect(cid):
            return {'mounts': [('/lc-trusted-keepalive', False)], 'network_mode': 'container:guard', 'image': 'img'}

        async def image_id(ref):
            return 'img'

        async def service_exec(command, **kwargs):
            scripts.append(command)
            return SimpleNamespace(return_code=0, stdout='')

        async def no_sleep(_):
            return None

        docker._run_docker_compose_command = compose
        docker._inspect_state = inspect
        docker._image_id = image_id
        docker.service_exec = service_exec
        docker._scan_listeners = AsyncMock(return_value={"holders": [{"pid": 10, "ports": [8000]}]})
        with patch('secure_docker.asyncio.sleep', no_sleep):
            await docker._relaunch_services()
        launch = scripts[0]
        for key in ('HTTPS_PROXY', 'https_proxy', 'NO_PROXY', 'PIP_CERT', 'REQUESTS_CA_BUNDLE', 'LISTEN_FDS'):
            self.assertNotIn(key + '=', launch)
        self.assertIn('host.docker.internal', PACKAGE_EXEC_ENV['HTTPS_PROXY'])
        self.assertNotIn('18282', launch)
        self.assertIn('APP_MODE=prod', launch)
        # Same name, the Agent's own value: kept (only the injected package value is removed).
        self.assertIn('SSL_CERT_FILE=/opt/app/own-ca.pem', launch)


if __name__ == '__main__':
    unittest.main()
