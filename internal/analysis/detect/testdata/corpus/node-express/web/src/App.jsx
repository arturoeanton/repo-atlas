import React from 'react';
import { createBrowserRouter, RouterProvider, Routes, Route, BrowserRouter } from 'react-router-dom';
import axios from 'axios';
import UserPage from './UserPage';
import Settings from './Settings';

export const router = createBrowserRouter([
  { path: '/settings', element: <Settings /> },
]);

export async function loadUser(id) {
  const { data } = await axios.get(`/api/users/${id}`);
  return data;
}

export default function App() {
  return (
    <BrowserRouter>
      <Routes>
        <Route path="/users/:id" element={<UserPage />} />
      </Routes>
    </BrowserRouter>
  );
}
