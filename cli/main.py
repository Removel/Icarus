import argparse
import os
import subprocess
import sys

from .config import ROOT, base_env, load_config


def main():
    parser = argparse.ArgumentParser(prog='icarus', description='Icarus 单机服务管理')
    commands = parser.add_subparsers(dest='command', required=True)
    commands.add_parser('init', help='检查 .env，准备依赖、数据库和服务凭据')
    for name in ('start', 'stop', 'restart', 'status', 'logs'):
        cmd = commands.add_parser(name)
        cmd.add_argument('service', nargs='?',
                         choices=('backend', 'mem', 'agent', 'webui'))
        if name == 'logs':
            cmd.add_argument('--no-follow', action='store_true')
    if (ROOT / 'apps/tui/scripts/start.sh').is_file():
        commands.add_parser('tui', help='打开已安装的本机终端客户端')
    args, extra = parser.parse_known_args()
    if extra and args.command != 'tui':
        parser.error('参数无效')
    os.umask(0o077)
    try:
        cfg = load_config()
        if args.command == 'tui':
            env = dict(base_env(), ICARUS_ENVIRONMENT_READY='1', ICARUS_DATA_DIR=str(cfg.data))
            for key in ('TERM', 'COLORTERM', 'DISPLAY', 'WAYLAND_DISPLAY', 'XDG_RUNTIME_DIR', 'XAUTHORITY',
                        'DBUS_SESSION_BUS_ADDRESS', 'WSL_INTEROP', 'WSL_DISTRO_NAME', 'SSH_AUTH_SOCK'):
                if key in os.environ:
                    env[key] = os.environ[key]
            return subprocess.call([ROOT / 'apps/tui/scripts/start.sh', '--gateway-url',
                                    f'ws://127.0.0.1:{cfg.ports["agent"]}/rpc', *extra], env=env)
        if args.command in ('init', 'start', 'restart'):
            cfg.validate()
        from .runtime import run
        return run(cfg, args)
    except (ValueError, KeyError, OSError, RuntimeError, subprocess.SubprocessError) as exc:
        print(f'icarus: {exc}', file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        return 130
