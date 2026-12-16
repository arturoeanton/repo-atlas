import type { NextApiRequest, NextApiResponse } from 'next';

export default async function handler(req: NextApiRequest, res: NextApiResponse) {
  const { slug } = req.query;
  if (req.method === 'POST') {
    return res.status(201).json({ created: slug });
  }
  res.status(200).json({ slug, method: req.method });
}
