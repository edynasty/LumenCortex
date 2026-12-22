"""Print the nf_tables generation from the caller's already pinned Linux netns."""
import socket
import struct


def decode(raw):
    if len(raw) < 28:
        raise ValueError('unexpected GETGEN reply length')
    length, kind, _, seq, _ = struct.unpack_from('=IHHII', raw)
    if length != len(raw) or kind != (10 << 8 | 15) or seq != 1 or raw[16:18] != b'\0\0':
        raise ValueError('invalid GETGEN reply')
    fields = {}
    offset = 20
    while offset < length:
        size, raw_type = struct.unpack_from('=HH', raw, offset)
        kind = raw_type & 0x3fff
        if size < 4 or offset + size > length or kind not in (1, 2, 3) or kind in fields:
            raise ValueError('invalid GETGEN attribute')
        fields[kind] = raw[offset + 4:offset + size]
        offset += (size + 3) & ~3
    if offset != length or len(fields.get(1, b'')) != 4:
        raise ValueError('missing kernel generation')
    return struct.unpack('!I', fields[1])[0]


def main():
    request = struct.pack('=IHHII', 20, 10 << 8 | 16, 1, 1, 0) + b'\0' * 4
    with socket.socket(socket.AF_NETLINK, socket.SOCK_RAW, 12) as sock:
        sock.settimeout(3)
        sock.bind((0, 0))
        sock.sendto(request, (0, 0))
        raw, _, flags, sender = sock.recvmsg(4096)
        if flags & (socket.MSG_TRUNC | socket.MSG_CTRUNC) or sender != (0, 0):
            raise ValueError('untrusted GETGEN sender or truncated reply')
    print(decode(raw))


if __name__ == '__main__':
    main()
