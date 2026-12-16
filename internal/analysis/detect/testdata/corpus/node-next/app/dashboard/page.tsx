'use client';

import Link from 'next/link';
import { useEffect, useState } from 'react';

export default function DashboardPage() {
  const [users, setUsers] = useState<{ id: number; name: string }[]>([]);

  useEffect(() => {
    fetch('/api/users').then((r) => r.json()).then(setUsers);
  }, []);

  return (
    <ul>
      {users.map((u) => (
        <li key={u.id}>
          <Link href={`/users/${u.id}`}>{u.name}</Link>
        </li>
      ))}
    </ul>
  );
}
